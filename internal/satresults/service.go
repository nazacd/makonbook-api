package satresults

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/hollihop"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/places"
	db "github.com/nazacd/makonbook-api/internal/satresults/satresultsdb"
)

// Teachers' SAT results (spec 37). A certificate comes in (from the results
// bot, or the group's history), is read and checked, its student is found
// in HolliHop and each subject is credited to the teacher who taught it
// before the sitting. One result is kept per sitting (College Board's record
// locator); the same sitting sent again is noted, and a better copy (College
// Board's own file) replaces the one kept.

// Statuses of a result.
const (
	StatusCounted  = "counted"
	StatusReview   = "review"
	StatusNotOurs  = "not_ours"
	StatusRejected = "rejected"
)

// Sources of a certificate.
const (
	SourceTelegram = "telegram"
	SourceImport   = "import"
)

// Outcomes of a post.
const (
	PostNew        = "new"
	PostAgain      = "again"
	PostBetter     = "better"
	PostUnreadable = "unreadable"
)

// More ways a result's student is settled, beside Decide's.
const (
	// ByPerson: chosen by a person in the admin panel (or the name was
	// linked to the student by one before).
	ByPerson Outcome = "person"
	// BySender: a picture with no name, credited to the teacher of the
	// account that sent it (the group's history only).
	BySender Outcome = "sender"
	// Online: HolliHop has no such student in a group before the test
	// (nobody with the name, nobody alike enough, or only one who joined
	// after it): a student of the Online department, credited to the
	// teacher of the first account that sent it with a teacher, else to
	// the department with no teacher (spec 37.4).
	Online Outcome = "online"
)

var (
	ErrNotFound  = errors.New("satresults: not found")
	ErrForbidden = errors.New("satresults: not in the admin's branches")
)

// InputError is a request the admin panel shouldn't have sent.
type InputError struct{ Message string }

func (e *InputError) Error() string { return e.Message }

// Service keeps the results.
type Service struct {
	pool   *pgxpool.Pool
	lib    *library
	places *places.Service
	now    func() time.Time

	mu  sync.Mutex
	run *RematchRun // the latest Match again since the API started

	names NameChecker // Claude, checking names under sureName (nil: off)

	read func(ctx context.Context, data []byte) (Report, error) // ReadPDF
}

func NewService(pool *pgxpool.Pool, hh HolliHop) *Service {
	s := &Service{pool: pool, places: places.NewService(pool), now: time.Now, read: ReadPDF}
	s.lib = &library{hh: hh, now: func() time.Time { return s.now() }}
	return s
}

// Warm starts reading HolliHop in the background, so the first certificate
// or visit to the admin panel finds it read.
func (s *Service) Warm(ctx context.Context) { s.lib.warm(ctx) }

// Offices are the offices SAT credits name, for the places (spec 38.5).
func (s *Service) Offices(ctx context.Context) (map[int32]string, error) {
	rows, err := db.New(s.pool).CreditOffices(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[int32]string, len(rows))
	for _, r := range rows {
		out[r.OfficeID] = r.OfficeName
	}
	return out, nil
}

// Certificate is one file sent to the results: a document of a message in
// the results group, or a file of its history.
type Certificate struct {
	Source     string // SourceTelegram or SourceImport
	ChatID     int64
	MessageID  int64
	Topic      string
	SenderID   int64 // Telegram user id, 0 when unknown
	SenderName string
	Caption    string
	PostedAt   time.Time
	Name       string // the file's name
	Mime       string
	Data       []byte
	// Read is what a person read off a picture (the history only); nil for
	// a PDF, which is read here.
	Read *Report
	// Teacher is who a picture with no name is credited to (the history
	// only): the sender's teacher and subject.
	Teacher *SenderTeacher
	// Problems: what a person found edited on a picture (the history only).
	Problems []string
}

// SenderTeacher is the HolliHop teacher an account sends results for, and
// their subject.
type SenderTeacher struct {
	TeacherID int32
	Subject   Subject
}

// Ingested is what came of a certificate.
type Ingested struct {
	ResultID int64
	Post     string // PostNew, PostAgain, PostBetter, PostUnreadable
	Before   bool   // this message's file was taken before: nothing changed
	Status   string
	Match    Outcome // how the student was settled
	Note     string
	Report   *Report
	// Counts: the subjects that earn points, with their credit (a teacher,
	// or a place alone: TeacherID 0).
	Counts map[Subject]Credit
	// Credits: every subject's credit of a counted result, earning points or
	// not, the teacher named as the statistics name them now.
	Credits map[Subject]Credit
	// Points: what each subject earns.
	Points     map[Subject]float64
	Thresholds Thresholds
}

// Ingest takes one certificate. Taking the same message's file again does
// nothing new.
func (s *Service) Ingest(ctx context.Context, c Certificate) (Ingested, error) {
	q := db.New(s.pool)
	sum := sha256.Sum256(c.Data)
	fileID, err := q.SaveFile(ctx, db.SaveFileParams{Sha256: sum[:], Name: c.Name, Mime: c.Mime, Data: c.Data})
	if err != nil {
		return Ingested{}, err
	}
	if p, err := q.PostOf(ctx, db.PostOfParams{ChatID: c.ChatID, MessageID: c.MessageID, FileID: big(fileID)}); err == nil {
		out := Ingested{Post: p.Outcome, Before: true}
		if p.ResultID.Valid {
			out, err = s.ingested(ctx, q, p.ResultID.Int64, p.Outcome, nil)
			out.Before = true
		}
		return out, err
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return Ingested{}, err
	}
	if c.SenderID != 0 {
		if err := q.SeeSender(ctx, db.SeeSenderParams{TelegramID: c.SenderID, Name: c.SenderName}); err != nil {
			return Ingested{}, err
		}
	}
	if c.PostedAt.IsZero() {
		c.PostedAt = s.now()
	}
	post := db.AddPostParams{Source: c.Source, ChatID: c.ChatID, MessageID: c.MessageID, Topic: c.Topic, SenderID: int8Or(c.SenderID),
		SenderName: c.SenderName, Caption: c.Caption, PostedAt: ts(c.PostedAt), FileID: big(fileID)}

	f := facts{source: c.Source, sender: c.SenderID, kind: "picture", validity: Picture, rep: c.Read}
	if f.rep != nil && len(c.Problems) > 0 {
		f.validity, f.problems = Inconsistent, c.Problems
	}
	if f.rep == nil {
		rep, err := s.read(ctx, c.Data)
		if err != nil && !errors.Is(err, ErrNotReport) {
			return Ingested{}, err // not the file's doing: it is tried again
		}
		if err != nil {
			post.Outcome = PostUnreadable
			if _, err := q.AddPost(ctx, post); err != nil {
				return Ingested{}, err
			}
			return Ingested{Post: PostUnreadable, Note: unreadable(err)}, nil
		}
		f.rep, f.kind = &rep, "pdf"
		f.validity, f.problems = rep.Check(s.now())
	}

	// The same sitting again: kept once, the better copy wins.
	known, err := s.sameSitting(ctx, q, f, fileID)
	if err != nil {
		return Ingested{}, err
	}
	locator := f.rep.Locator
	if f.validity == Inconsistent { // kept apart from the sitting it copies
		locator = ""
	}
	var id int64
	outcome := PostNew
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		switch {
		case known.id != 0 && rank(f.validity) <= rank(known.validity):
			id, outcome = known.id, PostAgain
		case known.id != 0:
			id, outcome = known.id, PostBetter
			if err := q.ReplaceFacts(ctx, db.ReplaceFactsParams{ID: id, FileID: big(fileID), Locator: textOr(locator), Kind: f.kind, Source: f.source,
				SenderID: int8Or(f.sender), Validity: string(f.validity), Problems: nonNil(f.problems), PaperName: f.rep.Name,
				TestDate: date(f.rep.TestDate), Total: score16(f.rep.Total), ReadingWriting: score16(f.rep.ReadingWriting), Math: score16(f.rep.Math)}); err != nil {
				return err
			}
		default:
			var err error
			id, err = q.AddResult(ctx, db.AddResultParams{FileID: big(fileID), Locator: textOr(locator), Kind: f.kind,
				Source: f.source, SenderID: int8Or(f.sender), Validity: string(f.validity), Problems: nonNil(f.problems),
				PaperName: f.rep.Name, TestDate: date(f.rep.TestDate), Total: score16(f.rep.Total),
				ReadingWriting: score16(f.rep.ReadingWriting), Math: score16(f.rep.Math)})
			if err != nil {
				return err
			}
		}
		post.ResultID, post.Outcome = big(id), outcome
		if _, err := q.AddPost(ctx, post); err != nil {
			return err
		}
		// Settled once the post is in, so its sender is one of the result's:
		// a sitting sent again settles again too, unless a person decided
		// it (a teacher sending an Online student's certificate after an
		// account with no teacher takes the credit, spec 37.4).
		if known.id != 0 && known.by != "" {
			return nil
		}
		return s.settle(ctx, q, id, c.Teacher)
	})
	if err != nil {
		return Ingested{}, err
	}
	if outcome != PostAgain && c.SenderID != 0 {
		if err := s.relearn(ctx); err != nil {
			return Ingested{}, err
		}
	}
	return s.ingested(ctx, q, id, outcome, f.rep)
}

// sitting is a result a copy belongs to.
type sitting struct {
	id       int64
	validity Validity
	by       string // who reviewed it, "" if nobody
}

// sameSitting finds the result a copy is of: the one with its record
// locator, else one with the same scores on the same day whose name is
// alike or, with a name missing, that the same account sent; else the
// result of the same file. An edited copy is only ever its own file again.
func (s *Service) sameSitting(ctx context.Context, q *db.Queries, f facts, fileID int64) (sitting, error) {
	if f.validity != Inconsistent && f.rep.Locator != "" {
		r, err := q.ResultByLocator(ctx, text(f.rep.Locator))
		if err == nil {
			return sitting{r.ID, Validity(r.Validity), r.ReviewedBy}, nil
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return sitting{}, err
		}
	}
	if f.validity != Inconsistent && !f.rep.TestDate.IsZero() {
		rows, err := q.ResultsLike(ctx, db.ResultsLikeParams{TestDate: date(f.rep.TestDate),
			ReadingWriting: score16(f.rep.ReadingWriting), Math: score16(f.rep.Math)})
		if err != nil {
			return sitting{}, err
		}
		for _, r := range rows {
			if r.Locator.Valid && f.rep.Locator != "" && r.Locator.String != f.rep.Locator {
				continue // another sitting with the same scores
			}
			if alike(f.rep.Name, r.PaperName) || (f.sender != 0 && r.SenderID.Valid && r.SenderID.Int64 == f.sender &&
				(strings.TrimSpace(f.rep.Name) == "" || strings.TrimSpace(r.PaperName) == "")) {
				return sitting{r.ID, Validity(r.Validity), r.ReviewedBy}, nil
			}
		}
	}
	r, err := q.ResultByFile(ctx, big(fileID))
	if err == nil {
		return sitting{r.ID, Validity(r.Validity), r.ReviewedBy}, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return sitting{}, err
	}
	return sitting{}, nil
}

// alike: two names on certificates are one student's.
func alike(a, b string) bool {
	if strings.TrimSpace(a) == "" || strings.TrimSpace(b) == "" {
		return false
	}
	return len(NewDirectory([]Person{{Name: b}}).Find(a, 1, sure)) == 1
}

// facts is what a certificate says, and where it came from.
type facts struct {
	source   string
	sender   int64
	kind     string
	validity Validity
	problems []string
	rep      *Report
}

// rank orders copies of one sitting: College Board's own file first.
func rank(v Validity) int {
	switch v {
	case Original:
		return 3
	case Resaved:
		return 2
	case Picture:
		return 1
	}
	return 0
}

func unreadable(err error) string {
	if errors.Is(err, ErrNotReport) {
		return "not an SAT score report from College Board"
	}
	return "the file could not be read as a PDF"
}

// ingested reports a result as it now stands.
func (s *Service) ingested(ctx context.Context, q *db.Queries, id int64, post string, rep *Report) (Ingested, error) {
	r, err := q.Result(ctx, id)
	if err != nil {
		return Ingested{}, err
	}
	out := Ingested{ResultID: id, Post: post, Status: r.Status, Match: Outcome(r.MatchOutcome), Note: r.Note, Report: rep,
		Counts: map[Subject]Credit{}, Credits: map[Subject]Credit{}, Points: map[Subject]float64{}}
	set, err := q.Settings(ctx)
	if err != nil {
		return Ingested{}, err
	}
	table := pointsOf(set)
	out.Thresholds = table.Thresholds()
	for _, subj := range Subjects {
		out.Points[subj] = table.Of(subj, int(score(subj, r.ReadingWriting, r.Math)))
	}
	if r.Status != StatusCounted {
		return out, nil
	}
	credits, err := q.Credits(ctx, []int64{id})
	if err != nil {
		return Ingested{}, err
	}
	merges, err := q.Merges(ctx)
	if err != nil {
		return Ingested{}, err
	}
	into := map[int32]int32{}
	for _, m := range merges {
		into[m.TeacherID] = m.IntoID
	}
	teacher := func(id int32) int32 {
		if to, ok := into[id]; ok {
			return to
		}
		return id
	}
	var ids []int32
	for _, c := range credits {
		if c.TeacherID.Valid {
			ids = append(ids, teacher(c.TeacherID.Int32))
		}
	}
	names, err := s.teacherNamesOf(ctx, ids)
	if err != nil {
		return Ingested{}, err
	}
	for _, c := range credits {
		if !c.TeacherID.Valid && !c.OfficeID.Valid && (r.MatchOutcome != string(Online) || c.Manual) {
			continue // counts nowhere
		}
		subj := Subject(c.Subject)
		cr := Credit{GroupID: c.GroupID.Int32, GroupName: c.GroupName, OfficeID: c.OfficeID.Int32, OfficeName: c.OfficeName}
		if c.TeacherID.Valid {
			id := teacher(c.TeacherID.Int32)
			name := c.TeacherName
			if id != c.TeacherID.Int32 {
				name = ""
			}
			cr.TeacherID, cr.TeacherName = id, names.row(id, name).Name
		}
		out.Credits[subj] = cr
		if out.Points[subj] > 0 {
			out.Counts[subj] = cr
		}
	}
	return out, nil
}

func score(s Subject, rw, math int16) int16 {
	if s == Math {
		return math
	}
	return rw
}

// settle decides a result's student, status and credits from its facts,
// unless a person already did. byHand is the sending account's teacher
// when the caller knows it.
func (s *Service) settle(ctx context.Context, q *db.Queries, id int64, byHand *SenderTeacher) error {
	f, err := q.Facts(ctx, id)
	if err != nil {
		return err
	}
	if f.ReviewedBy != "" {
		return nil // a person's word stands, a Not ours too
	}
	b, err := s.lib.get(ctx, false)
	if err != nil {
		return fmt.Errorf("read HolliHop: %w", err)
	}
	// own is the teacher of the first account that sent the result with a
	// teacher (spec 37.4): the import's teacher, else the accounts in the
	// order they sent it.
	looked := byHand != nil
	own := func() (*SenderTeacher, error) {
		if looked {
			return byHand, nil
		}
		looked = true
		teachers, err := s.SenderTeachers(ctx)
		if err != nil {
			return nil, err
		}
		senders, err := q.ResultSenders(ctx, big(id))
		if err != nil {
			return nil, err
		}
		if f.SenderID.Valid {
			senders = append(senders, f.SenderID.Int64)
		}
		for _, sd := range senders {
			if t, ok := teachers[sd]; ok {
				byHand = &t
				break
			}
		}
		return byHand, nil
	}
	blank := strings.TrimSpace(f.PaperName) == ""
	if blank {
		if _, err := own(); err != nil {
			return err
		}
	}
	test := f.TestDate.Time
	var d Decision
	var cands []Candidate
	switch {
	case blank && byHand != nil:
		cr := b.groups.Taught(byHand.TeacherID, byHand.Subject, test)
		d = Decision{Outcome: BySender, Why: "no name on the picture: credited to the sender's teacher",
			Credits: map[Subject]Credit{byHand.Subject: cr}}
	case blank:
		d = Decision{Outcome: Unclear, Why: "no name on the certificate"}
	default:
		sender := int32(0)
		if f.SenderID.Valid {
			if t, err := q.Sender(ctx, f.SenderID.Int64); err == nil && t.Valid {
				sender = t.Int32
			} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		d, cands, err = s.decide(ctx, q, b, f.PaperName, test, sender)
		if err != nil {
			return err
		}
		// HolliHop first: only a student it doesn't have in a group before
		// the test (nobody alike, nobody sure, or only one who joined after
		// it) is the Online department's; several who fit wait for a person.
		if d.Outcome == Unknown || d.Outcome == Later || (d.Outcome == Unclear && d.Partly) {
			t, err := own()
			if err != nil {
				return err
			}
			office, name, err := s.onlineOffice(ctx, b)
			if err != nil {
				return err
			}
			d = online(d, t, b.groups, test, office, name)
		}
	}
	set, err := q.Settings(ctx)
	if err != nil {
		return err
	}
	table := pointsOf(set)
	status, note := statusOf(f.Source, Validity(f.Validity), f.Problems, d)
	if status == StatusCounted && d.Outcome != Online {
		for _, subj := range Subjects {
			if c, ok := d.Credits[subj]; ok && c.TeacherID == 0 && table.Of(subj, int(score(subj, f.ReadingWriting, f.Math))) > 0 {
				status, note = StatusReview, fmt.Sprintf("HolliHop names no teacher for %s", c.GroupName)
			}
		}
	}
	return s.write(ctx, q, id, b, d, cands, status, note, "")
}

// online is the decision for a student HolliHop doesn't have (spec 37.4):
// the Online department's, the subject of the sending account's teacher
// (t, if any) theirs, and every other subject the department's with no
// teacher.
func online(d Decision, t *SenderTeacher, g *Groups, test time.Time, office int32, name string) Decision {
	why := "no such student in HolliHop"
	switch d.Outcome {
	case Later:
		why = "joined HolliHop after the test"
	case Unclear:
		why = "no student in HolliHop alike enough"
	}
	if t != nil {
		why += ": an Online student of the sender's teacher"
	} else {
		why += ": an Online student, no teacher (no account that sent it has one)"
	}
	if office == 0 {
		office, name = g.onlineID, g.onlineName
	}
	credits := map[Subject]Credit{}
	for _, subj := range Subjects {
		credits[subj] = Credit{OfficeID: office, OfficeName: name, Until: test}
	}
	if t != nil {
		credits[t.Subject] = g.Online(t.TeacherID, t.Subject, test, office, name)
	}
	return Decision{Outcome: Online, Why: why, Credits: credits}
}

// onlineOffice is the Online department's office: the one placed there
// (spec 38.5), else HolliHop's office named Online.
func (s *Service) onlineOffice(ctx context.Context, b *book) (int32, string, error) {
	pl, err := s.places.Load(ctx)
	if err != nil {
		return 0, "", err
	}
	if id, name := pl.Online(); id != 0 {
		if name == "" {
			name = "Online"
		}
		return id, name, nil
	}
	return b.groups.onlineID, b.groups.onlineName, nil
}

// write keeps a decision: the student, the status and the credits (a
// credit a person set stays).
func (s *Service) write(ctx context.Context, q *db.Queries, id int64, b *book, d Decision, cands []Candidate, status, note, by string) error {
	type offered struct {
		ID    int32   `json:"id"`
		Name  string  `json:"name"`
		Score float64 `json:"score"`
	}
	list := []offered{}
	for _, c := range cands[:min(len(cands), 6)] {
		list = append(list, offered{c.ID, c.Name, round2(c.Score)})
	}
	raw, err := json.Marshal(list)
	if err != nil {
		return err
	}
	p := db.SetMatchParams{ID: id, MatchOutcome: string(d.Outcome), MatchWhy: d.Why, Candidates: raw, Status: status, Note: note, ReviewedBy: by}
	if d.Student != nil {
		p.StudentID = pgtype.Int4{Int32: d.Student.ID, Valid: true}
		p.StudentName = d.Student.Name
		if d.Outcome != ByPerson {
			p.MatchScore = pgtype.Float4{Float32: float32(d.Student.Score), Valid: true}
		}
	}
	if err := q.SetMatch(ctx, p); err != nil {
		return err
	}
	var enr []hollihop.EdUnitStudent
	if d.Student != nil {
		enr = d.Student.Enrollments
	}
	return s.writeCredits(ctx, q, id, b, d.Credits, enr, d.Student != nil)
}

// writeCredits puts a result's credits as they are worked out now. A credit
// a person gave keeps its teacher, and a split its shares and who gets the
// bonus; with a student (known), what HolliHop says of them is read again
// (spec 37.4).
func (s *Service) writeCredits(ctx context.Context, q *db.Queries, id int64, b *book, credits map[Subject]Credit,
	enr []hollihop.EdUnitStudent, known bool) error {
	if err := q.ClearCredits(ctx, id); err != nil {
		return err
	}
	for _, subj := range Subjects {
		c, ok := credits[subj]
		if !ok {
			continue
		}
		if err := q.AddCredit(ctx, db.AddCreditParams{ResultID: id, Subject: string(subj), TeacherID: int4Or(c.TeacherID),
			TeacherName: b.teacherName(c.TeacherID), GroupID: int4Or(c.GroupID), GroupName: c.GroupName,
			OfficeID: int4Or(c.OfficeID), OfficeName: c.OfficeName, StudiedUntil: date(c.Facts.StudiedUntil),
			TaughtDays: days4(c.Facts.TaughtDays)}); err != nil {
			return err
		}
	}
	if !known {
		return nil
	}
	kept, err := q.Credits(ctx, []int64{id})
	if err != nil {
		return err
	}
	manual := false
	for _, c := range kept {
		manual = manual || c.Manual
	}
	if !manual {
		return nil
	}
	f, err := q.Facts(ctx, id)
	if err != nil {
		return err
	}
	test := f.TestDate.Time
	shares, err := q.CreditShares(ctx, []int64{id})
	if err != nil {
		return err
	}
	split := map[string]bool{}
	for _, sh := range shares {
		split[sh.Subject] = true
	}
	for _, c := range kept {
		if !c.Manual {
			continue
		}
		// A split's own row: only how long ago the student left counts
		// (its shares are a person's), so the subject's facts, no days.
		teacher := c.TeacherID.Int32
		if split[c.Subject] {
			teacher = 0
		}
		fs := b.groups.Facts(enr, teacher, Subject(c.Subject), test)
		days := days4(fs.TaughtDays)
		if split[c.Subject] {
			days = pgtype.Int4{}
		}
		if err := q.SetCreditFacts(ctx, db.SetCreditFactsParams{ResultID: id, Subject: c.Subject,
			StudiedUntil: date(fs.StudiedUntil), TaughtDays: days}); err != nil {
			return err
		}
	}
	for _, sh := range shares {
		fs := b.groups.Facts(enr, sh.TeacherID, Subject(sh.Subject), test)
		if err := q.SetShareFacts(ctx, db.SetShareFactsParams{ResultID: id, Subject: sh.Subject, TeacherID: sh.TeacherID,
			TaughtDays: days4(fs.TaughtDays), LastDay: date(fs.LastDay)}); err != nil {
			return err
		}
	}
	return nil
}

// recredit credits a result a person decided again by the rules as they
// are now: its student and status stay, and credits a person gave keep
// their teachers. A student HolliHop no longer lists keeps the credits as
// they were.
func (s *Service) recredit(ctx context.Context, q *db.Queries, id int64) error {
	f, err := q.Facts(ctx, id)
	if err != nil {
		return err
	}
	if !f.StudentID.Valid {
		return nil
	}
	b, err := s.lib.get(ctx, false)
	if err != nil {
		return fmt.Errorf("read HolliHop: %w", err)
	}
	enr, ok := b.enrollments[f.StudentID.Int32]
	if !ok {
		return nil
	}
	return s.writeCredits(ctx, q, id, b, b.groups.Attribute(enr, f.TestDate.Time), enr, true)
}

// decide matches a name: a name a person linked before goes to their
// student, else Decide among the students alike.
func (s *Service) decide(ctx context.Context, q *db.Queries, b *book, name string, test time.Time, sender int32) (Decision, []Candidate, error) {
	cands := b.candidates(name)
	if key := NameKey(name); key != "" {
		id, err := q.NameLink(ctx, key)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return Decision{}, nil, err
		}
		if st, ok := b.students[id]; err == nil && ok {
			c := Candidate{Found: Found{Person: Person{ID: id, Name: studentName(st)}, Likeness: Likeness{1, 1}}, Enrollments: b.enrollments[id]}
			if !Studied(c.Enrollments, test) {
				return Decision{Outcome: Later, Why: "joined after the test (the name was linked by a person)"}, cands, nil
			}
			return Decision{Outcome: ByPerson, Student: &c, Why: "the name was linked to this student by a person",
				Credits: b.groups.Attribute(c.Enrollments, test)}, cands, nil
		}
	}
	verdicts, err := s.checkNames(ctx, q, b, name, cands, test)
	if err != nil {
		return Decision{}, nil, err
	}
	return b.groups.Decide(cands, test, sender, verdicts), cands, nil
}

// checkNames asks Claude about the students who studied here before the
// test and are alike to the name, but under sureName (spec 37.3): what it
// said before first, the rest asked once and kept. nil when nothing needs
// asking, there is no checker, or it fails (the names are then matched as
// before).
func (s *Service) checkNames(ctx context.Context, q *db.Queries, b *book, name string, cands []Candidate, test time.Time) (map[int32]NameVerdict, error) {
	key := NameKey(name)
	if s.names == nil || key == "" {
		return nil, nil
	}
	var ask []Candidate
	for _, c := range cands {
		if !Studied(c.Enrollments, test) {
			continue
		}
		if c.Score >= sureName {
			return nil, nil // sure enough without asking
		}
		if c.Score >= maybe && len(ask) < checkMost {
			ask = append(ask, c)
		}
	}
	if len(ask) == 0 {
		return nil, nil
	}
	ids := make([]int32, len(ask))
	for i, c := range ask {
		ids[i] = c.ID
	}
	before, err := q.NameChecks(ctx, db.NameChecksParams{NameKey: key, StudentIds: ids, Prompt: namePromptVersion})
	if err != nil {
		return nil, err
	}
	out := map[int32]NameVerdict{}
	for _, v := range before {
		out[v.StudentID] = NameVerdict{Same: v.Same, Reason: v.Reason}
	}
	for _, c := range ask {
		if _, ok := out[c.ID]; ok {
			continue
		}
		// Asked before each name: the one before may have taken a while.
		if s.mayBeRefused(ctx, q, b, name, cands) {
			for _, c := range ask {
				if _, ok := out[c.ID]; !ok {
					out[c.ID] = NameVerdict{Withheld: true, Reason: withheldName}
				}
			}
			return out, nil
		}
		v, err := s.names.Same(ctx, name, c.Name, b.groupNames(c.Enrollments))
		if err != nil {
			slog.WarnContext(ctx, "SAT results: Claude didn't check a name", "error", err)
			return nil, nil
		}
		out[c.ID] = v
		if err := q.SaveNameCheck(ctx, db.SaveNameCheckParams{NameKey: key, StudentID: c.ID, Same: v.Same, Reason: v.Reason,
			Model: s.names.Model(), Prompt: namePromptVersion}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

const withheldName = "Not checked: somebody with a similar name doesn't let the AI read their data. Please compare the names yourself."

// mayBeRefused says whether a certificate's name must not go to the AI: when
// one of the students alike said no (spec 45.1), or it is surely (sure) the name
// of anybody else who did, or when that can't be told. A person then compares
// the names, and nothing is kept of it. Everybody else is held to more than the
// students alike: at floor, nearly every name would wait once some hundred
// people have said no.
func (s *Service) mayBeRefused(ctx context.Context, q *db.Queries, b *book, name string, cands []Candidate) bool {
	rows, err := q.NoAINames(ctx)
	if err != nil {
		slog.WarnContext(ctx, "SAT results: who lets the AI read their data wasn't read; a name isn't checked", "error", err)
		return true
	}
	var names []Person
	for _, r := range rows {
		if r.PersonKind == people.KindStudent && slices.ContainsFunc(cands, func(c Candidate) bool { return c.ID == r.PersonID }) {
			return true
		}
		for _, n := range []string{r.FirstName + " " + r.LastName, r.OwnFirst + " " + r.OwnLast, r.StaffName, r.Waiting} {
			names = append(names, Person{ID: r.PersonID, Name: n})
		}
		if st, ok := b.students[r.PersonID]; ok && r.PersonKind == people.KindStudent { // as HolliHop has them now
			names = append(names, Person{ID: r.PersonID, Name: studentName(st)})
		}
	}
	return len(NewDirectory(names).Find(name, 1, sure)) > 0
}

// statusOf is whether a result counts: a valid file (College Board's own
// from the bot), a student who was ours.
func statusOf(source string, v Validity, problems []string, d Decision) (string, string) {
	switch {
	case v == Inconsistent:
		return StatusRejected, "edited: " + strings.Join(problems, "; ")
	case source == SourceTelegram && v != Original:
		return StatusRejected, "not College Board's own PDF: " + strings.Join(problems, "; ")
	}
	switch d.Outcome {
	case Matched, ByPerson, BySender, Online:
		return StatusCounted, ""
	case Unclear:
		return StatusReview, d.Why
	}
	return StatusNotOurs, d.Why
}

// LearnSenders works out each account's teacher from the results it sent:
// the teacher credited in most of them (at least three, and 70 %), and
// returns the accounts whose teacher changed. An account a person set is
// left alone.
func (s *Service) LearnSenders(ctx context.Context) ([]int64, error) {
	q := db.New(s.pool)
	learned, err := s.learned(ctx, q)
	if err != nil {
		return nil, err
	}
	senders, err := q.Senders(ctx)
	if err != nil {
		return nil, err
	}
	var changed []int64
	for _, sd := range senders {
		if !sd.Learned {
			continue
		}
		t := learned[sd.TelegramID]
		if (t.TeacherID == 0 && !sd.TeacherID.Valid) || (sd.TeacherID.Valid && sd.TeacherID.Int32 == t.TeacherID) {
			continue
		}
		if err := q.SetSender(ctx, db.SetSenderParams{TelegramID: sd.TelegramID, TeacherID: int4Or(t.TeacherID), Learned: true}); err != nil {
			return nil, err
		}
		changed = append(changed, sd.TelegramID)
	}
	return changed, nil
}

// relearn works out the accounts' teachers again, and their pictures with no
// name follow.
func (s *Service) relearn(ctx context.Context) error {
	changed, err := s.LearnSenders(ctx)
	if err != nil {
		return err
	}
	_, err = s.followSenders(ctx, changed)
	return err
}

// followSenders settles again the results of the accounts given that follow
// the account's teacher (pictures with no name, online students, names
// several students fit), for their teachers now, and says how many changed.
func (s *Service) followSenders(ctx context.Context, senders []int64) (int, error) {
	if len(senders) == 0 {
		return 0, nil
	}
	ids, err := db.New(s.pool).SenderFollowers(ctx, senders)
	if err != nil {
		return 0, err
	}
	return s.resettle(ctx, ids, nil)
}

// learned is each account's teacher by the evidence, with the subject
// they're credited in.
func (s *Service) learned(ctx context.Context, q *db.Queries) (map[int64]SenderTeacher, error) {
	ev, err := q.SenderEvidence(ctx)
	if err != nil {
		return nil, err
	}
	totals, err := q.SenderTotals(ctx)
	if err != nil {
		return nil, err
	}
	total := map[int64]int32{}
	for _, t := range totals {
		total[t.SenderID] = t.N
	}
	type key struct {
		sender  int64
		teacher int32
	}
	n := map[key]int32{}
	subj := map[key]map[Subject]int32{}
	for _, e := range ev {
		k := key{e.SenderID, e.TeacherID}
		n[k] += e.N
		if subj[k] == nil {
			subj[k] = map[Subject]int32{}
		}
		subj[k][Subject(e.Subject)] += e.N
	}
	out := map[int64]SenderTeacher{}
	best := map[int64]int32{}
	for k, c := range n {
		if c < 3 || float64(c) < 0.7*float64(total[k.sender]) {
			continue
		}
		if c > best[k.sender] || (c == best[k.sender] && k.teacher < out[k.sender].TeacherID) {
			best[k.sender] = c
			st := SenderTeacher{TeacherID: k.teacher, Subject: English}
			if subj[k][Math] > subj[k][English] {
				st.Subject = Math
			}
			out[k.sender] = st
		}
	}
	return out, nil
}

// SenderTeachers is each account's teacher as it stands (set by a person,
// or learned), with the subject.
func (s *Service) SenderTeachers(ctx context.Context) (map[int64]SenderTeacher, error) {
	q := db.New(s.pool)
	learned, err := s.learned(ctx, q)
	if err != nil {
		return nil, err
	}
	senders, err := q.Senders(ctx)
	if err != nil {
		return nil, err
	}
	b, err := s.lib.get(ctx, false)
	if err != nil {
		return nil, err
	}
	merges, err := q.Merges(ctx)
	if err != nil {
		return nil, err
	}
	// A teacher whose groups are all under a record merged into them
	// teaches what that record does.
	usual := func(t int32) Subject {
		if sub := b.groups.Usual(t); sub != "" {
			return sub
		}
		for _, m := range merges {
			if m.IntoID == t {
				if sub := b.groups.Usual(m.TeacherID); sub != "" {
					return sub
				}
			}
		}
		return ""
	}
	out := map[int64]SenderTeacher{}
	for _, sd := range senders {
		if !sd.TeacherID.Valid {
			continue
		}
		st := SenderTeacher{TeacherID: sd.TeacherID.Int32, Subject: usual(sd.TeacherID.Int32)}
		if l, ok := learned[sd.TelegramID]; ok && l.TeacherID == st.TeacherID {
			st.Subject = l.Subject
		}
		if st.Subject != "" {
			out[sd.TelegramID] = st
		}
	}
	return out, nil
}

// RematchRun is a Match again in the background: reading HolliHop, then
// settling the results one by one; done or failed at the end.
type RematchRun struct {
	State      string     `json:"state"`
	Done       int        `json:"done"`
	Total      int        `json:"total"`
	Changed    int        `json:"changed"`
	Problem    string     `json:"problem"`
	StartedAt  *time.Time `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
}

// The states of a Match again.
const (
	RematchIdle     = "idle" // none since the API started
	RematchReading  = "reading"
	RematchMatching = "matching"
	RematchDone     = "done"
	RematchFailed   = "failed"
)

// rematchTimeout bounds a Match again in the background.
const rematchTimeout = 30 * time.Minute

// StartRematch starts Match again in the background, or returns the one
// under way. It runs apart from any request: with a few hundred results it
// takes longer than a request may last.
func (s *Service) StartRematch() RematchRun {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.run; r != nil && (r.State == RematchReading || r.State == RematchMatching) {
		return *r
	}
	now := s.now()
	s.run = &RematchRun{State: RematchReading, StartedAt: &now}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), rematchTimeout)
		defer cancel()
		changed, err := s.rematch(ctx, s.progress)
		s.mu.Lock()
		defer s.mu.Unlock()
		end := s.now()
		s.run.State, s.run.Changed, s.run.FinishedAt = RematchDone, changed, &end
		if err != nil {
			s.run.State, s.run.Problem = RematchFailed, problemOf(err)
			slog.WarnContext(ctx, "SAT results: Match again failed", "done", s.run.Done, "error", err)
			return
		}
		slog.InfoContext(ctx, "SAT results: Match again", "results", s.run.Total, "changed", changed,
			"took", end.Sub(*s.run.StartedAt).Round(time.Second).String())
	}()
	return *s.run
}

// RematchStatus is the latest Match again, or an idle one.
func (s *Service) RematchStatus() RematchRun {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run == nil {
		return RematchRun{State: RematchIdle}
	}
	return *s.run
}

// progress notes how far the Match again under way has come.
func (s *Service) progress(done, total, changed int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run != nil {
		s.run.State, s.run.Done, s.run.Total, s.run.Changed = RematchMatching, done, total, changed
	}
}

// problemOf says in words why a Match again stopped.
func problemOf(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "It took longer than 30 minutes and was stopped. Press Match again to carry on: the results already done stay."
	case strings.Contains(err.Error(), "HolliHop"):
		return "HolliHop couldn't be read just now. Try again in a few minutes."
	}
	return "Something went wrong part of the way. Press Match again to carry on: the results already done stay."
}

// Rematch matches again every result a person hasn't decided, with
// HolliHop read afresh and the rules as they are now, and credits again the
// ones a person decided (their student kept).
func (s *Service) Rematch(ctx context.Context) (int, error) {
	return s.rematch(ctx, nil)
}

func (s *Service) rematch(ctx context.Context, progress func(done, total, changed int)) (int, error) {
	if _, err := s.lib.get(ctx, true); err != nil {
		return 0, fmt.Errorf("read HolliHop: %w", err)
	}
	q := db.New(s.pool)
	ids, err := q.ResultsForRematch(ctx)
	if err != nil {
		return 0, err
	}
	decided, err := q.ResultsToRecredit(ctx)
	if err != nil {
		return 0, err
	}
	return s.resettleAll(ctx, ids, decided, progress)
}

// resettle settles results again as they would be now, and says how many
// changed: their status, student or credited teachers.
func (s *Service) resettle(ctx context.Context, ids []int64, progress func(done, total, changed int)) (int, error) {
	return s.resettleAll(ctx, ids, nil, progress)
}

// resettleAll settles ids again and credits decided again (results a person
// decided: recredit), and says how many changed. progress, if any, hears
// after each one.
func (s *Service) resettleAll(ctx context.Context, ids, decided []int64, progress func(done, total, changed int)) (int, error) {
	q := db.New(s.pool)
	changed := 0
	total := len(ids) + len(decided)
	if progress != nil {
		progress(0, total, 0)
	}
	for i, id := range append(append([]int64(nil), ids...), decided...) {
		before, err := s.outcome(ctx, q, id)
		if err != nil {
			return changed, err
		}
		again := s.settle
		if i >= len(ids) {
			again = func(ctx context.Context, q *db.Queries, id int64, _ *SenderTeacher) error {
				return s.recredit(ctx, q, id)
			}
		}
		err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return again(ctx, db.New(tx), id, nil) })
		if err != nil {
			return changed, err
		}
		after, err := s.outcome(ctx, q, id)
		if err != nil {
			return changed, err
		}
		if after != before {
			changed++
		}
		if progress != nil {
			progress(i+1, total, changed)
		}
	}
	return changed, nil
}

// outcome is what a result came to, to tell whether settling it changed it.
func (s *Service) outcome(ctx context.Context, q *db.Queries, id int64) (string, error) {
	r, err := q.Result(ctx, id)
	if err != nil {
		return "", err
	}
	credits, err := q.Credits(ctx, []int64{id})
	if err != nil {
		return "", err
	}
	out := fmt.Sprintf("%s %d %v", r.Status, r.StudentID.Int32, r.StudentID.Valid)
	for _, c := range credits {
		out += fmt.Sprintf(" %s:%d", c.Subject, c.TeacherID.Int32)
	}
	return out, nil
}

func round2(f float64) float64 { return float64(int(f*100+0.5)) / 100 }

func big(v int64) pgtype.Int8 { return pgtype.Int8{Int64: v, Valid: true} }

func int8Or(v int64) pgtype.Int8 { return pgtype.Int8{Int64: v, Valid: v != 0} }

func int4Or(v int32) pgtype.Int4 { return pgtype.Int4{Int32: v, Valid: v != 0} }

func text(s string) pgtype.Text { return pgtype.Text{String: s, Valid: true} }

func textOr(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: !t.IsZero()} }

// days4 is a number of days for the database, NULL for 0 (unknown).
func days4(n int) pgtype.Int4 {
	if n <= 0 || n > math.MaxInt32 {
		return pgtype.Int4{}
	}
	return pgtype.Int4{Int32: int32(n), Valid: true}
}

func date(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: !t.IsZero()} }

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// UpdateOffset is the results bot's place in Telegram's updates.
func (s *Service) UpdateOffset(ctx context.Context) (int64, error) {
	return db.New(s.pool).UpdateOffset(ctx)
}

// SaveUpdateOffset keeps the results bot's place in Telegram's updates.
func (s *Service) SaveUpdateOffset(ctx context.Context, offset int64) error {
	return db.New(s.pool).SaveUpdateOffset(ctx, offset)
}

// score16 is a score as the table keeps it: a report's figures have 4 digits
// at most, and nothing past them is a score.
func score16(v int) int16 {
	return int16(min(max(v, 0), 9999)) //nolint:gosec // clamped
}

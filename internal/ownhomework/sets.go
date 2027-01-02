package ownhomework

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/examtests"
	"github.com/nazacd/makonbook-api/internal/ownhomework/ownhomeworkdb"
	"github.com/nazacd/makonbook-api/internal/permissions"
	"github.com/nazacd/makonbook-api/internal/practice"
)

// A set's state as the teacher sees it.
const (
	StateReading = "reading"
	StateFailed  = "failed"
	StateCheck   = "check" // some questions wait for a look
	StateReady   = "ready" // can be given
)

// States in the database.
const (
	dbReading = "reading"
	dbFailed  = "failed"
	dbRead    = "read"
)

const (
	maxTitle     = 120
	maxGiven     = 500 // questions of one homework (spec 23.1)
	fileLinkTime = 15 * time.Minute
	setPrefix    = practice.OwnFigures // every file of a set is under it
)

// Set is a teacher's set of questions.
type Set struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Subject   string    `json:"subject"`
	State     string    `json:"state"`
	Questions int       `json:"questions"` // that would be given
	ToCheck   int       `json:"to_check"`
	LeftOut   int       `json:"left_out"`
	Pictures  int       `json:"pictures"`
	Note      *string   `json:"note"` // e.g. fewer questions were read than the PDF seems to have
	Progress  *Progress `json:"progress"`
	Problem   *Problem  `json:"problem"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Archived  bool      `json:"archived"`
	Given     GivenTo   `json:"given"`
	File      SetFile   `json:"file"`
}

// Progress is how far a set's reading is.
type Progress struct {
	Step    string `json:"step"`
	Percent int    `json:"percent"`
	Text    string `json:"text"`
	// Waiting: it goes on by itself after a while. busy: the AI has much to
	// do; school: the office has to look at something first.
	Waiting *string `json:"waiting"`
}

// Problem is why a set couldn't be read.
type Problem struct {
	Code     string `json:"code"`
	Message  string `json:"message"`
	WhatToDo string `json:"what_to_do"`
	CanRetry bool   `json:"can_retry"`
}

// GivenTo is how often a set was given, and to whom.
type GivenTo struct {
	Times  int          `json:"times"`
	LastAt *time.Time   `json:"last_at"`
	Groups []GivenGroup `json:"groups"`
}

// GivenGroup is a group that was given a set.
type GivenGroup struct {
	ID     int32     `json:"id"`
	Name   string    `json:"name"`
	Times  int       `json:"times"`
	LastAt time.Time `json:"last_at"`
}

// SetFile is the PDF a set was read from.
type SetFile struct {
	Name  string `json:"name"`
	Pages *int   `json:"pages"`
}

const (
	problemPages   = "too_many_pages"
	problemStopped = "stopped"
)

// waiting is what a teacher is told while a reading waits.
var waiting = map[string]string{
	"busy":   "Still reading. It takes longer than usual, and goes on by itself. We tell you when it is done.",
	"school": "The school has to look at this first. You don't have to do anything: the reading goes on by itself after that, and we tell you when it is done.",
}

// problemOfSet is why a set couldn't be read, with its numbers.
func problemOfSet(ctx context.Context, q *ownhomeworkdb.Queries, r ownhomeworkdb.HomeworkSet) (Problem, error) {
	code := r.Problem.String
	p, ok := problems[code]
	if !ok {
		p, code = problems[problemStopped], problemStopped
	}
	p.Code = code
	if code == problemPages && r.Pages.Valid {
		set, err := q.Settings(ctx)
		if err != nil {
			return p, err
		}
		if r.Pages.Int32 > int32(set.MaxPages) {
			p.Message = fmt.Sprintf("This PDF has %d pages. One homework can have up to %d.", r.Pages.Int32, set.MaxPages)
		}
	}
	return p, nil
}

// problems by code: what is told, and whether going on from where it
// stopped can help.
var problems = map[string]Problem{
	"no_questions": {Message: "We found no exercises in this PDF that students could answer.",
		WhatToDo: "Upload the pages with the exercises, not the explanations. A photo should be straight and sharp."},
	"too_many_questions": {Message: "This PDF has too many exercises for one homework.",
		WhatToDo: "Upload only the pages you want to give: up to 120 questions."},
	problemPages: {Message: "The PDF has too many pages.", WhatToDo: "Upload only the pages with the homework."}, // problemOfSet says how many
	"unreadable": {Message: "The PDF couldn't be opened: it may be damaged or behind a password.",
		WhatToDo: "Open it on your computer or phone, save it as a new PDF, and upload that one."},
	"unclear": {Message: "Too many of the questions couldn't be read.", WhatToDo: "Upload a sharper scan or a straight photo of the pages."},
	problemMonth: {Message: "The school has used what it set aside for reading PDFs this month, so the reading stopped. What was read is kept.",
		WhatToDo: "Try again next month, or ask the office. Your saved sets can still be given.", CanRetry: true},
	permissions.CodeAINotAllowed: {Message: "You chose not to let the AI read what you write, so the reading stopped.",
		WhatToDo: "You can allow it in your settings, then try again.", CanRetry: true},
	problemStopped: {Message: "Reading stopped before the end. Nothing is wrong with your file.", WhatToDo: "Try again: it goes on from where it stopped.", CanRetry: true},
}

// steps in the order they run, with what is told and the share of the time
// each takes, to the percent it ends at.
var steps = []struct {
	name, told, text string
	to               int
}{
	{"queued", "queued", "Waiting for its turn", 2},
	{"count", "queued", "Opening the file", 3},
	{"outline", "parts", "Finding the exercises", 10},
	{"read", "questions", "Reading the questions", 45},
	{"key", "key", "Reading the answers", 48},
	{"figures", "pictures", "Cutting out the questions and pictures", 60},
	{"redraw", "pictures", "Cutting out the questions and pictures", 60},
	{"solve", "solving", "Solving the questions", 99},
	{"check", "solving", "Comparing the answers", 100},
}

func progressOf(step string, done, total int) *Progress {
	from := 0
	for _, st := range steps {
		if st.name == step {
			p := from
			if total > 0 {
				p += (st.to - from) * min(done, total) / total
			}
			return &Progress{Step: st.told, Percent: p, Text: st.text}
		}
		from = st.to
	}
	return &Progress{Step: "queued", Percent: 0, Text: steps[0].text}
}

// views are sets as their teacher sees them.
func (s *Service) views(ctx context.Context, rows []ownhomeworkdb.HomeworkSet) ([]Set, error) {
	out := make([]Set, 0, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	q := s.q()
	ids := make([]pgtype.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	counts, err := q.SetCounts(ctx, ids)
	if err != nil {
		return nil, err
	}
	given, err := q.SetGiven(ctx, ids)
	if err != nil {
		return nil, err
	}
	imports, err := q.LastImports(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		x := Set{ID: uuidText(r.ID), Title: r.Title, Subject: r.Subject, CreatedAt: r.CreatedAt.Time.UTC(), UpdatedAt: r.UpdatedAt.Time.UTC(),
			Archived: r.ArchivedAt.Valid, File: SetFile{Name: r.FileName}, Given: GivenTo{Groups: []GivenGroup{}}}
		if r.Pages.Valid {
			n := int(r.Pages.Int32)
			x.File.Pages = &n
		}
		for _, c := range counts {
			if c.SetID == r.ID {
				x.Questions, x.ToCheck, x.LeftOut, x.Pictures = int(c.Questions), int(c.ToCheck), int(c.LeftOut), int(c.Pictures)
			}
		}
		for _, g := range given {
			if g.SetID == r.ID {
				at := g.LastAt.Time.UTC()
				if x.Given.LastAt == nil {
					x.Given.LastAt = &at // the latest comes first
				}
				x.Given.Times += int(g.Times)
				x.Given.Groups = append(x.Given.Groups, GivenGroup{ID: g.GroupID, Name: g.GroupName, Times: int(g.Times), LastAt: at})
			}
		}
		switch {
		case r.State == dbReading:
			x.State = StateReading
			x.Progress = progressOf("queued", 0, 0)
			for _, j := range imports {
				if j.SetID == r.ID && !j.FinishedAt.Valid {
					x.Progress = progressOf(j.Step, int(j.Done), int(j.Total))
					if j.Waiting.Valid {
						why := "school"
						if j.Waiting.String == waitBusy {
							why = waitBusy
						}
						x.Progress.Waiting, x.Progress.Text = &why, waiting[why]
					}
				}
			}
		case r.State == dbFailed:
			x.State = StateFailed
			p, err := problemOfSet(ctx, q, r)
			if err != nil {
				return nil, err
			}
			x.Problem = &p
		case x.ToCheck > 0 || x.Questions == 0:
			x.State = StateCheck
		default:
			x.State = StateReady
		}
		if r.Note != "" && r.State == dbRead {
			x.Note = &r.Note
		}
		out = append(out, x)
	}
	return out, nil
}

// row reads a set of the teacher's.
func (s *Service) row(ctx context.Context, q *ownhomeworkdb.Queries, teacher int32, id string) (ownhomeworkdb.HomeworkSet, error) {
	u, ok := parseUUID(id)
	if !ok {
		return ownhomeworkdb.HomeworkSet{}, ErrNotFound
	}
	r, err := q.GetSet(ctx, u)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && r.TeacherID != teacher) {
		return r, ErrNotFound
	}
	return r, err
}

// Set is one set of the teacher's.
func (s *Service) Set(ctx context.Context, teacher int32, id string) (Set, error) {
	r, err := s.row(ctx, s.q(), teacher, id)
	if err != nil {
		return Set{}, err
	}
	out, err := s.views(ctx, []ownhomeworkdb.HomeworkSet{r})
	if err != nil {
		return Set{}, err
	}
	return out[0], nil
}

// Sets lists the teacher's sets, last used (given or made) first.
func (s *Service) Sets(ctx context.Context, teacher int32, search string, archived bool, offset, limit int32) ([]Set, int, error) {
	// What the teacher types is no pattern.
	search = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(clip(strings.TrimSpace(search), 100))
	q := s.q()
	rows, err := q.ListSets(ctx, ownhomeworkdb.ListSetsParams{TeacherID: teacher, Archived: archived, Q: search, Lim: limit, Off: offset})
	if err != nil {
		return nil, 0, err
	}
	total, err := q.CountSets(ctx, ownhomeworkdb.CountSetsParams{TeacherID: teacher, Archived: archived, Q: search})
	if err != nil {
		return nil, 0, err
	}
	out, err := s.views(ctx, rows)
	return out, int(total), err
}

// change runs fn on a set of the teacher's, locked.
func (s *Service) change(ctx context.Context, teacher int32, id string, fn func(q *ownhomeworkdb.Queries, r ownhomeworkdb.HomeworkSet) error) error {
	return s.changeTx(ctx, teacher, id, func(tx pgx.Tx, r ownhomeworkdb.HomeworkSet) error { return fn(ownhomeworkdb.New(tx), r) })
}

func (s *Service) changeTx(ctx context.Context, teacher int32, id string, fn func(tx pgx.Tx, r ownhomeworkdb.HomeworkSet) error) error {
	u, ok := parseUUID(id)
	if !ok {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := ownhomeworkdb.New(tx)
		r, err := q.LockSet(ctx, ownhomeworkdb.LockSetParams{ID: u, TeacherID: teacher})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		return fn(tx, r)
	})
}

// SetChange is a new title, or into the archive and out of it.
type SetChange struct {
	Title    *string `json:"title"`
	Archived *bool   `json:"archived"`
}

func (s *Service) ChangeSet(ctx context.Context, teacher int32, id string, in SetChange) (Set, error) {
	err := s.change(ctx, teacher, id, func(q *ownhomeworkdb.Queries, r ownhomeworkdb.HomeworkSet) error {
		p := ownhomeworkdb.SaveSetParams{ID: r.ID, Title: r.Title, Archived: r.ArchivedAt.Valid}
		if in.Title != nil {
			p.Title = strings.TrimSpace(*in.Title)
			if n := len([]rune(p.Title)); n == 0 || n > maxTitle {
				return &InputError{fmt.Sprintf("The title is 1 to %d characters.", maxTitle)}
			}
		}
		if in.Archived != nil {
			p.Archived = *in.Archived
		}
		return q.SaveSet(ctx, p)
	})
	if err != nil {
		return Set{}, err
	}
	return s.Set(ctx, teacher, id)
}

// DeleteSet removes a set never given, with its files.
func (s *Service) DeleteSet(ctx context.Context, teacher int32, id string) error {
	var keys []string
	err := s.change(ctx, teacher, id, func(q *ownhomeworkdb.Queries, r ownhomeworkdb.HomeworkSet) error {
		given, err := q.SetGiven(ctx, []pgtype.UUID{r.ID})
		if err != nil {
			return err
		}
		if len(given) > 0 {
			return &StateError{Status: 409, Code: CodeSetUsed, Message: "This set was given to a group. Archive it instead: it goes out of your list, and the homework stays."}
		}
		qs, err := q.Questions(ctx, r.ID)
		if err != nil {
			return err
		}
		keys = filesOf(r, qs)
		if err := q.EndImports(ctx, r.ID); err != nil {
			return err
		}
		return q.DeleteSet(ctx, r.ID)
	})
	if err != nil || s.store == nil {
		return err
	}
	for _, k := range keys {
		if err := s.store.Delete(ctx, k); err != nil {
			s.log.WarnContext(ctx, "homework set: a file left in the bucket", "key", k, "err", err)
		}
	}
	return nil
}

func filesOf(r ownhomeworkdb.HomeworkSet, qs []ownhomeworkdb.HomeworkSetQuestion) []string {
	var keys []string
	if r.File.Valid {
		keys = append(keys, r.File.String)
	}
	keys = append(keys, r.OldFiles...)
	pages := map[string]string{}
	_ = json.Unmarshal(r.PageFiles, &pages)
	for _, k := range pages {
		keys = append(keys, k)
	}
	for _, x := range qs {
		if x.Cut.Valid {
			keys = append(keys, x.Cut.String)
		}
		keys = append(keys, figureFiles(read(x).figures)...)
	}
	slices.Sort(keys)
	return slices.DeleteFunc(slices.Compact(keys), func(k string) bool { return k == "" })
}

func figureFiles(figs []examtests.Figure) []string {
	var keys []string
	for _, f := range figs {
		for _, k := range []string{f.Key, f.Cut} {
			if k != "" && !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
	}
	return keys
}

// Retry goes on with a reading that stopped, from where it was.
func (s *Service) Retry(ctx context.Context, teacher int32, id string) (Set, error) {
	err := s.changeTx(ctx, teacher, id, func(tx pgx.Tx, r ownhomeworkdb.HomeworkSet) error {
		q := ownhomeworkdb.New(tx)
		if r.State != dbFailed || !problems[r.Problem.String].CanRetry {
			return &StateError{Status: 409, Code: CodeSetState, Message: "Only a reading that stopped can be tried again."}
		}
		l, err := s.limits(ctx, tx, teacher)
		if err != nil {
			return err
		}
		if !l.On && *l.WhyOff != "day_limit" { // it was counted when it was uploaded
			return l.refusal()
		}
		last, err := q.LastImports(ctx, []pgtype.UUID{r.ID})
		if err != nil {
			return err
		}
		if len(last) == 0 {
			return ErrNotFound
		}
		if err := q.ReopenImport(ctx, last[0].ID); err != nil {
			return err
		}
		return q.SetState(ctx, ownhomeworkdb.SetStateParams{ID: r.ID, State: dbReading})
	})
	if err != nil {
		return Set{}, err
	}
	return s.Set(ctx, teacher, id)
}

// Files ---------------------------------------------------------------------------------

// Link is a file for a short while.
type Link struct {
	URL       string    `json:"url"`
	Name      string    `json:"name"`
	Pages     *int      `json:"pages"`
	ExpiresAt time.Time `json:"expires_at"`
}

// File links the PDF a set was read from.
func (s *Service) File(ctx context.Context, teacher int32, id string) (Link, error) {
	r, err := s.row(ctx, s.q(), teacher, id)
	if err != nil {
		return Link{}, err
	}
	if s.store == nil || !r.File.Valid {
		return Link{}, ErrNotFound
	}
	url, err := s.store.PresignGet(r.File.String, fileLinkTime)
	if err != nil {
		return Link{}, err
	}
	out := Link{URL: url, Name: r.FileName, ExpiresAt: s.now().Add(fileLinkTime).UTC()}
	if r.Pages.Valid {
		n := int(r.Pages.Int32)
		out.Pages = &n
	}
	return out, nil
}

// Page is one page of the PDF as a light picture.
type Page struct {
	Page  int                 `json:"page"`
	Pages int                 `json:"pages"`
	Image *practice.ImageLink `json:"image"` // null: not drawn
}

func (s *Service) Page(ctx context.Context, teacher int32, id string, n int) (Page, error) {
	r, err := s.row(ctx, s.q(), teacher, id)
	if err != nil {
		return Page{}, err
	}
	if n < 1 || !r.Pages.Valid || n > int(r.Pages.Int32) {
		return Page{}, ErrNotFound
	}
	return Page{Page: n, Pages: int(r.Pages.Int32), Image: s.picture(pageKey(r, n))}, nil
}

// pageKey is a page's light picture ("": none).
func pageKey(r ownhomeworkdb.HomeworkSet, n int) string {
	pages := map[string]string{}
	_ = json.Unmarshal(r.PageFiles, &pages)
	return pages[strconv.Itoa(n)]
}

// sized reads a picture's size from its key: every picture of a set is
// stored as "<name>-<width>x<height>.<ext>".
var sized = regexp.MustCompile(`-(\d{1,5})x(\d{1,5})\.[a-z]+$`)

// picture links a picture of a set; nil when there is none.
func (s *Service) picture(key string) *practice.ImageLink {
	if key == "" || s.store == nil || !strings.HasPrefix(key, setPrefix) {
		return nil
	}
	url, err := s.store.PresignGet(key, practice.LinkTTL)
	if err != nil {
		s.log.Warn("homework set: a picture's link", "err", err)
		return nil
	}
	out := &practice.ImageLink{URL: url}
	if m := sized.FindStringSubmatch(key); m != nil {
		w, _ := strconv.Atoi(m[1])
		h, _ := strconv.Atoi(m[2])
		out.Width, out.Height = int32(w), int32(h) //nolint:gosec // five digits
	}
	return out
}

// sizedName puts a picture's size in its name.
func sizedName(name string, w, h int) string {
	ext := path.Ext(name)
	return fmt.Sprintf("%s-%dx%d%s", strings.TrimSuffix(name, ext), w, h, ext)
}

package support

import (
	"context"
	"errors"
	"slices"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/postgres"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
	"github.com/nazacd/makonbook-api/internal/satresults"
	"github.com/nazacd/makonbook-api/internal/support/supportdb"
)

// The office's side (spec 36.2): choosing support teachers among HolliHop's
// teachers (or making their account: accounts.go), each for one branch (a branch admin only for theirs), their
// profile and hours, the topics (every branch's), and the lessons.

// AdminTeacher is a support teacher in the office's list.
type AdminTeacher struct {
	ID       int32   `json:"id"`
	Name     string  `json:"name"`
	PhotoURL *string `json:"photo_url"`
	// Portrait: has the public photo (spec 37.10) students and parents see.
	Portrait bool     `json:"portrait"`
	Office   Office   `json:"office"`
	Subjects []string `json:"subjects"`
	Headline string   `json:"headline"`
	Active   bool     `json:"active"`
	Employed bool     `json:"employed"`  // false: fired or gone from HolliHop, or switched off
	MadeHere bool     `json:"made_here"` // added in the panel: HolliHop has no card
	Off      bool     `json:"off"`       // the role (or the account made here) is switched off
	Waiting  int      `json:"waiting"`   // requests waiting for a time
	Planned  int      `json:"planned"`   // sessions planned
	Done     int      `json:"done"`      // sessions held
	Ratings  int      `json:"ratings"`
	Average  float64  `json:"average"`
}

// Teachers lists the support teachers of the admin's branches.
func (s *Service) Teachers(ctx context.Context, sc scope.Offices) ([]AdminTeacher, error) {
	q := supportdb.New(s.pool)
	if err := s.closeOldNow(ctx); err != nil {
		return nil, err
	}
	rows, err := q.AdminTeachers(ctx, supportdb.AdminTeachersParams{AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return nil, err
	}
	out := make([]AdminTeacher, 0, len(rows))
	for _, r := range rows {
		t := AdminTeacher{ID: r.TeacherID, Name: name(r.FirstName, r.LastName), PhotoURL: teacherPhoto(r.PhotoID), Portrait: r.HasPortrait, Office: Office{r.OfficeID, r.OfficeName},
			Subjects: r.Subjects, Headline: r.Headline, Active: r.Active, Employed: r.Employed, MadeHere: r.MadeHere, Off: r.Ended, Waiting: int(r.Waiting), Planned: int(r.Planned),
			Done: int(r.Done), Ratings: int(r.Ratings)}
		if t.Ratings > 0 {
			t.Average = float64(int(r.Average*10+0.5)) / 10
		}
		if t.Subjects == nil {
			t.Subjects = []string{}
		}
		out = append(out, t)
	}
	return out, nil
}

// Candidate is a HolliHop teacher who could become a support teacher, with
// the branches of the groups they teach now.
type Candidate struct {
	ID      int32    `json:"id"`
	Name    string   `json:"name"`
	Offices []Office `json:"offices"`
}

// Options is what the "Add a support teacher" form chooses from.
type Options struct {
	Offices    []Office    `json:"offices"` // the admin's branches
	Candidates []Candidate `json:"candidates"`
}

func (s *Service) offices(ctx context.Context, q *supportdb.Queries, sc scope.Offices) ([]Office, map[int32]string, error) {
	rows, err := q.Offices(ctx, supportdb.OfficesParams{AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return nil, nil, err
	}
	out := make([]Office, len(rows))
	by := map[int32]string{}
	for i, r := range rows {
		out[i] = Office{r.ID, r.Name}
		by[r.ID] = r.Name
	}
	return out, by, nil
}

// Candidates finds HolliHop's working teachers by name who aren't support
// teachers yet. A branch admin sees the ones teaching in their branches and
// the ones teaching no group (HolliHop doesn't say where those work).
func (s *Service) Candidates(ctx context.Context, sc scope.Offices, query string) (Options, error) {
	q := supportdb.New(s.pool)
	own, _, err := s.offices(ctx, q, sc)
	if err != nil {
		return Options{}, err
	}
	_, every, err := s.offices(ctx, q, scope.Offices{All: true})
	if err != nil {
		return Options{}, err
	}
	rows, err := q.Candidates(ctx, supportdb.CandidatesParams{Query: trimmedQuery(query), AllOffices: sc.All, OfficeIds: sc.List(), Today: s.today()})
	if err != nil {
		return Options{}, err
	}
	out := Options{Offices: own, Candidates: make([]Candidate, 0, len(rows))}
	for _, r := range rows {
		c := Candidate{ID: r.ID, Name: name(r.FirstName, r.LastName), Offices: []Office{}}
		for _, o := range r.OfficeIds {
			c.Offices = append(c.Offices, Office{o, every[o]})
		}
		sort.Slice(c.Offices, func(i, j int) bool { return c.Offices[i].Name < c.Offices[j].Name })
		out.Candidates = append(out.Candidates, c)
	}
	return out, nil
}

func trimmedQuery(v string) string {
	r := []rune(v)
	if len(r) > 60 {
		r = r[:60]
	}
	return string(r)
}

// TeacherInput is a support teacher's record as the office sets it.
type TeacherInput struct {
	TeacherID   int32    `json:"teacher_id"` // HolliHop's teacher; adding only
	OfficeID    int32    `json:"office_id"`
	Headline    string   `json:"headline"`
	Bio         string   `json:"bio"`
	Subjects    []string `json:"subjects"`
	Languages   string   `json:"languages"`
	Room        string   `json:"room"`
	MeetingLink string   `json:"meeting_link"`
	NoticeHours int      `json:"notice_hours"`
	Active      bool     `json:"active"`
}

func (in *TeacherInput) check(sc scope.Offices) error {
	own := OwnProfile{Headline: in.Headline, Bio: in.Bio, Languages: in.Languages, Room: in.Room, MeetingLink: in.MeetingLink}
	if err := own.check(); err != nil {
		return err
	}
	in.Headline, in.Bio, in.Languages, in.Room, in.MeetingLink = own.Headline, own.Bio, own.Languages, own.Room, own.MeetingLink
	var err error
	if in.Subjects, err = checkSubjects(in.Subjects); err != nil {
		return err
	}
	if in.NoticeHours < 0 || in.NoticeHours > 72 {
		return &InputError{"the notice is 0 to 72 hours"}
	}
	if !sc.Has(in.OfficeID) {
		return &InputError{"choose one of your branches"}
	}
	return nil
}

// AdminTeacherDetail is a support teacher's page in the panel.
type AdminTeacherDetail struct {
	Profile Profile `json:"profile"`
	// PortraitURL is the public photo (spec 37.10), null without one;
	// Profile.PhotoURL is the one they chose, else this one.
	PortraitURL *string        `json:"portrait_url"`
	Employed    bool           `json:"employed"`
	AddedBy     string         `json:"added_by"`
	AddedAt     time.Time      `json:"added_at"`
	Hours       []Window       `json:"hours"`
	Sessions    []Session      `json:"sessions"` // planned
	History     []Session      `json:"history"`
	Waiting     []WaitingTopic `json:"waiting"`
	Reviews     []NamedReview  `json:"reviews"`
	Average     float64        `json:"average"`
	Removable   bool           `json:"removable"` // never had a request or a session
	Offices     []Office       `json:"offices"`   // the admin's branches, to move them to
	// Account: someone the office added here (null: HolliHop's teacher).
	Account *Account `json:"account"`
	// OffAt: switched off then, by OffBy (null: on).
	OffAt *time.Time `json:"off_at"`
	OffBy *string    `json:"off_by"`
	// CanSwitchOn: POST …/on works.
	CanSwitchOn bool `json:"can_switch_on"`
	// Joined: they came from an account made here, so they stay a support
	// teacher whatever their lessons in HolliHop, until switched off or fired.
	Joined bool `json:"joined"`
	// Deleted: HolliHop doesn't list them any more. They can't come back
	// under this card: a new account is the way.
	Deleted bool `json:"deleted"`
	// Overlaps are planned sessions at one hour: two accounts of theirs were
	// joined, and both had one.
	Overlaps []Overlap  `json:"overlaps"`
	Log      []LogEntry `json:"log"`
}

// Overlap is two planned sessions that meet.
type Overlap struct {
	StartsAt time.Time `json:"starts_at"` // of the later one
	Sessions []string  `json:"sessions"`
	Topics   []string  `json:"topics"`
}

// overlapsOf finds the planned sessions that meet, in order.
func overlapsOf(sessions []Session, now time.Time) []Overlap {
	out := []Overlap{}
	for i, a := range sessions {
		for _, b := range sessions[i+1:] {
			if a.Status != SessionScheduled || b.Status != SessionScheduled || !a.EndsAt.After(now) || !b.EndsAt.After(now) ||
				!a.StartsAt.Before(b.EndsAt) || !b.StartsAt.Before(a.EndsAt) {
				continue
			}
			o := Overlap{StartsAt: a.StartsAt, Sessions: []string{a.ID, b.ID}, Topics: []string{a.Topic.Name, b.Topic.Name}}
			if b.StartsAt.After(o.StartsAt) {
				o.StartsAt = b.StartsAt
			}
			out = append(out, o)
		}
	}
	return out
}

// NamedReview is a rating with the student's name: the office's to read.
type NamedReview struct {
	Review
	Student string `json:"student"`
}

// adminTeacher reads a support teacher of the admin's branches.
func (s *Service) adminTeacher(ctx context.Context, q *supportdb.Queries, sc scope.Offices, teacher int32) (supportdb.GetSupportTeacherRow, error) {
	t, err := q.GetSupportTeacher(ctx, teacher)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !sc.Has(t.OfficeID)) {
		return t, ErrNotFound
	}
	return t, err
}

// lockTeacher locks a support teacher of the admin's branches to change
// them, and reads them as they are then. The teacher's row comes first, as
// in a join (people.HoldTeacher): the log's foreign key takes it anyway, and
// after the support record it could wait for a join that waits for this. An
// account joined to its card meanwhile isn't there any more (ErrNotFound).
func (s *Service) lockTeacher(ctx context.Context, tx pgx.Tx, q *supportdb.Queries, sc scope.Offices, teacher int32) (supportdb.GetSupportTeacherRow, error) {
	if held, err := people.HoldTeacher(ctx, tx, teacher); errors.Is(err, people.ErrNotFound) || (err == nil && held != teacher) {
		return supportdb.GetSupportTeacherRow{}, ErrNotFound
	} else if err != nil {
		return supportdb.GetSupportTeacherRow{}, err
	}
	if _, err := q.LockSupportTeacher(ctx, teacher); errors.Is(err, pgx.ErrNoRows) {
		return supportdb.GetSupportTeacherRow{}, ErrNotFound
	} else if err != nil {
		return supportdb.GetSupportTeacherRow{}, err
	}
	return s.adminTeacher(ctx, q, sc, teacher)
}

// Teacher is a support teacher's page in the panel.
func (s *Service) Teacher(ctx context.Context, sc scope.Offices, teacher int32) (AdminTeacherDetail, error) {
	q := supportdb.New(s.pool)
	if err := s.closeOldNow(ctx); err != nil {
		return AdminTeacherDetail{}, err
	}
	t, err := s.adminTeacher(ctx, q, sc, teacher)
	if err != nil {
		return AdminTeacherDetail{}, err
	}
	// The planner has the rest; the panel adds the names under the ratings.
	p, err := s.planner(ctx, q, t)
	if err != nil {
		return AdminTeacherDetail{}, err
	}
	out := AdminTeacherDetail{Profile: p.Profile, PortraitURL: teacherPhoto(t.PortraitID), Employed: t.Employed, AddedBy: t.AddedBy, AddedAt: t.CreatedAt.Time.UTC(), Hours: p.Hours,
		Sessions: p.Sessions, History: p.History, Waiting: p.Waiting, Reviews: []NamedReview{}, Average: p.Reviews.Average}
	reviews, err := q.ReviewsOf(ctx, teacher)
	if err != nil {
		return AdminTeacherDetail{}, err
	}
	for _, r := range reviews {
		out.Reviews = append(out.Reviews, NamedReview{Review: Review{Rating: int(r.Rating), Feedback: r.Feedback, Topic: r.TopicName, At: r.RatedAt.Time.UTC()},
			Student: name(r.FirstName, r.LastName)})
	}
	used, err := q.SupportTeacherUsed(ctx, teacher)
	if err != nil {
		return AdminTeacherDetail{}, err
	}
	// An account made here is switched off instead, and so is a teacher it
	// was joined to: without the role it would be a teacher of nothing, and
	// its page has the log.
	out.Removable = !used && !t.MadeHere && !t.Joined
	out.CanSwitchOn, out.Joined, out.Deleted = canSwitchOn(t), t.Joined, t.Deleted
	out.Overlaps = overlapsOf(p.Sessions, s.now())
	if t.MadeHere {
		out.Account = &Account{FirstName: t.AccountFirst, LastName: t.AccountLast, Phone: t.PhoneRaw}
		if s.ownPassword != nil && t.Employed {
			if out.Account.OwnPassword, err = s.ownPassword(ctx, people.KindTeacher, teacher); err != nil {
				return AdminTeacherDetail{}, err
			}
		}
	}
	if t.Ended {
		at, by := t.EndedAt.Time.UTC(), t.EndedBy
		out.OffAt, out.OffBy = &at, &by
	}
	if out.Log, err = s.logOf(ctx, q, teacher); err != nil {
		return AdminTeacherDetail{}, err
	}
	if out.Offices, _, err = s.offices(ctx, q, sc); err != nil {
		return AdminTeacherDetail{}, err
	}
	return out, nil
}

// AddTeacher makes a HolliHop teacher a support teacher of one of the
// admin's branches.
func (s *Service) AddTeacher(ctx context.Context, sc scope.Offices, by string, in TeacherInput) (AdminTeacherDetail, error) {
	if err := in.check(sc); err != nil {
		return AdminTeacherDetail{}, err
	}
	err := postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		if _, err := people.HoldTeacher(ctx, tx, in.TeacherID); err != nil && !errors.Is(err, people.ErrNotFound) {
			return err
		}
		employed, err := q.TeacherState(ctx, in.TeacherID)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !employed) {
			return &InputError{"choose a teacher who works at SAT MAKON now"}
		}
		if err != nil {
			return err
		}
		if cur, err := q.GetSupportTeacher(ctx, in.TeacherID); err == nil {
			where := "another branch"
			if sc.Has(cur.OfficeID) {
				where = cur.OfficeName
			}
			if cur.Ended {
				return &StateError{CodeTaken, "They were a support teacher of " + where + ": switch them on in the list instead."}
			}
			return &StateError{CodeTaken, "They're a support teacher of " + where + " already."}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		mine, err := s.mayChoose(ctx, q, sc, in.TeacherID)
		if err != nil {
			return err
		}
		if !mine {
			return &InputError{"they teach in other branches: ask their branch's admin, or a manager"}
		}
		if err := s.insertTeacher(ctx, q, in.TeacherID, by, in); err != nil {
			return err
		}
		return s.logChange(ctx, q, in.TeacherID, by, "added", nil)
	})
	if err != nil {
		return AdminTeacherDetail{}, err
	}
	return s.Teacher(ctx, sc, in.TeacherID)
}

func (s *Service) insertTeacher(ctx context.Context, q *supportdb.Queries, id int32, by string, in TeacherInput) error {
	err := q.InsertSupportTeacher(ctx, supportdb.InsertSupportTeacherParams{TeacherID: id, OfficeID: in.OfficeID, Headline: in.Headline,
		Bio: in.Bio, Subjects: in.Subjects, Languages: in.Languages, Room: in.Room, MeetingLink: in.MeetingLink,
		NoticeHours: int16(in.NoticeHours), Active: in.Active, AddedBy: by}) //nolint:gosec // 0…72
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return &StateError{CodeTaken, "They're a support teacher already."}
	}
	return err
}

// ChangeTeacher changes a support teacher's record; a branch admin keeps
// them in their branches.
func (s *Service) ChangeTeacher(ctx context.Context, sc scope.Offices, by string, teacher int32, in TeacherInput) (AdminTeacherDetail, error) {
	if err := in.check(sc); err != nil {
		return AdminTeacherDetail{}, err
	}
	err := postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		was, err := s.lockTeacher(ctx, tx, q, sc, teacher)
		if err != nil {
			return err
		}
		if was.Ended {
			return &StateError{CodeOff, "They're switched off: switch them on first."}
		}
		if err := s.logRecord(ctx, q, by, was, in); err != nil {
			return err
		}
		return q.UpdateSupportTeacher(ctx, supportdb.UpdateSupportTeacherParams{TeacherID: teacher, OfficeID: in.OfficeID, Headline: in.Headline,
			Bio: in.Bio, Subjects: in.Subjects, Languages: in.Languages, Room: in.Room, MeetingLink: in.MeetingLink,
			NoticeHours: int16(in.NoticeHours), Active: in.Active}) //nolint:gosec // 0…72
	})
	if err != nil {
		return AdminTeacherDetail{}, err
	}
	return s.Teacher(ctx, sc, teacher)
}

// logRecord logs what a change of the record changes, if anything.
func (s *Service) logRecord(ctx context.Context, q *supportdb.Queries, by string, was supportdb.GetSupportTeacherRow, in TeacherInput) error {
	fields, detail := []string{}, map[string]any{}
	for _, f := range []struct {
		name string
		same bool
	}{
		{"headline", was.Headline == in.Headline}, {"bio", was.Bio == in.Bio}, {"subjects", slices.Equal(was.Subjects, in.Subjects)},
		{"languages", was.Languages == in.Languages}, {"room", was.Room == in.Room}, {"meeting_link", was.MeetingLink == in.MeetingLink},
		{"notice_hours", int(was.NoticeHours) == in.NoticeHours}, {"active", was.Active == in.Active}, {"office", was.OfficeID == in.OfficeID},
	} {
		if !f.same {
			fields = append(fields, f.name)
		}
	}
	if len(fields) == 0 {
		return nil
	}
	if was.OfficeID != in.OfficeID {
		_, names, err := s.offices(ctx, q, scope.Offices{All: true})
		if err != nil {
			return err
		}
		detail["office_from"], detail["office_to"] = was.OfficeName, names[in.OfficeID]
	}
	if was.Active != in.Active {
		detail["active"] = in.Active
	}
	detail["fields"] = fields
	return s.logChange(ctx, q, was.TeacherID, by, "changed", detail)
}

// SetHours replaces a support teacher's weekly hours, for the office.
func (s *Service) SetHours(ctx context.Context, sc scope.Offices, by string, teacher int32, in []Window) (AdminTeacherDetail, error) {
	raw, err := checkWindows(in)
	if err != nil {
		return AdminTeacherDetail{}, err
	}
	err = postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		if _, err := s.lockTeacher(ctx, tx, q, sc, teacher); err != nil {
			return err
		}
		if err := s.logChange(ctx, q, teacher, by, "hours", nil); err != nil {
			return err
		}
		return saveWindows(ctx, q, teacher, raw)
	})
	if err != nil {
		return AdminTeacherDetail{}, err
	}
	return s.Teacher(ctx, sc, teacher)
}

// SetPortrait gives a support teacher of the admin's branches their public
// photo (spec 37.10: what students see while they have none of their own,
// and the only one parents see); nil takes it away.
func (s *Service) SetPortrait(ctx context.Context, sc scope.Offices, by string, teacher int32, data []byte) (AdminTeacherDetail, error) {
	if s.portraits == nil {
		return AdminTeacherDetail{}, ErrNotFound
	}
	if data != nil {
		if _, err := satresults.CheckPortrait(data); err != nil {
			return AdminTeacherDetail{}, err
		}
	}
	err := postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		if _, err := s.lockTeacher(ctx, tx, q, sc, teacher); err != nil {
			return err
		}
		return s.logChange(ctx, q, teacher, by, "photo", map[string]any{"removed": data == nil})
	})
	if err != nil {
		return AdminTeacherDetail{}, err
	}
	if data == nil {
		err = s.portraits.RemovePortrait(ctx, teacher)
	} else {
		_, err = s.portraits.SetPortrait(ctx, teacher, data)
	}
	if errors.Is(err, satresults.ErrNotFound) {
		err = ErrNotFound
	}
	if err != nil {
		return AdminTeacherDetail{}, err
	}
	return s.Teacher(ctx, sc, teacher)
}

// RemoveTeacher takes back the choice of a support teacher who never had a
// request or a session; one who had is switched off instead, and so is an
// account made here.
func (s *Service) RemoveTeacher(ctx context.Context, sc scope.Offices, by string, teacher int32) error {
	err := postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		t, err := s.lockTeacher(ctx, tx, q, sc, teacher)
		if err != nil {
			return err
		}
		if t.MadeHere || t.Joined {
			return &StateError{CodeUsed, "Their account was made here: switch them off instead."}
		}
		used, err := q.SupportTeacherUsed(ctx, teacher)
		if err != nil {
			return err
		}
		if used {
			return &StateError{CodeUsed, "They have had requests or lessons: switch them off instead, so the history stays."}
		}
		if err := s.logChange(ctx, q, teacher, by, "removed", nil); err != nil {
			return err
		}
		return q.DeleteSupportTeacher(ctx, teacher)
	})
	if err != nil {
		return err
	}
	s.replan(ctx) // whom they served has no support teacher now
	return nil
}

// AdminTopic is a topic with how often it was asked for.
type AdminTopic struct {
	Topic
	Position int  `json:"position"`
	Active   bool `json:"active"`
	Requests int  `json:"requests"`
}

// TopicInput is a topic as the panel sets it.
type TopicInput struct {
	Subject     string `json:"subject"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Minutes     int    `json:"minutes"`
	Capacity    int    `json:"capacity"`
	Position    int    `json:"position"`
	Active      bool   `json:"active"`
}

func (in *TopicInput) check() error {
	if in.Subject != "english" && in.Subject != "math" {
		return &InputError{"the subject is english or math"}
	}
	var err error
	if in.Name, err = trimmed(in.Name, topicNameMax, "the name"); err != nil {
		return err
	}
	if in.Name == "" {
		return &InputError{"name the topic"}
	}
	if in.Description, err = trimmed(in.Description, topicDescMax, "the description"); err != nil {
		return err
	}
	if in.Minutes < 15 || in.Minutes > 180 {
		return &InputError{"a session is 15 to 180 minutes"}
	}
	if in.Capacity < 1 || in.Capacity > 50 {
		return &InputError{"a session has 1 to 50 seats"}
	}
	if in.Position < 0 || in.Position > 10000 {
		return &InputError{"the position is 0 to 10000"}
	}
	return nil
}

// Topics lists every topic, retired ones too.
func (s *Service) Topics(ctx context.Context) ([]AdminTopic, error) {
	rows, err := supportdb.New(s.pool).AllTopics(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]AdminTopic, 0, len(rows))
	for _, r := range rows {
		if r.Written {
			continue // a teacher's own words for one booking
		}
		out = append(out, AdminTopic{Topic: Topic{ID: r.ID, Subject: r.Subject, Name: r.Name, Description: r.Description, Minutes: int(r.Minutes), Capacity: int(r.Capacity)},
			Position: int(r.Position), Active: r.Active, Requests: int(r.Requests)})
	}
	return out, nil
}

// SaveTopic adds a topic (id 0) or changes one; topics are the same in every
// branch, so only those who see every branch change them. A topic is retired, never
// deleted: requests keep it.
func (s *Service) SaveTopic(ctx context.Context, sc scope.Offices, id int64, in TopicInput) ([]AdminTopic, error) {
	if !sc.All {
		return nil, ErrForbidden
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	q := supportdb.New(s.pool)
	var err error
	if id == 0 {
		_, err = q.InsertTopic(ctx, supportdb.InsertTopicParams{Subject: in.Subject, Name: in.Name, Description: in.Description,
			Minutes: int16(in.Minutes), Capacity: int16(in.Capacity), Position: int32(in.Position), Active: in.Active}) //nolint:gosec // checked
	} else {
		var n int64
		n, err = q.UpdateTopic(ctx, supportdb.UpdateTopicParams{ID: id, Subject: in.Subject, Name: in.Name, Description: in.Description,
			Minutes: int16(in.Minutes), Capacity: int16(in.Capacity), Position: int32(in.Position), Active: in.Active}) //nolint:gosec // checked
		if err == nil && n == 0 {
			return nil, ErrNotFound
		}
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return nil, &InputError{"a topic of that subject has that name already"}
	}
	if err != nil {
		return nil, err
	}
	return s.Topics(ctx)
}

// AdminSession is a session in the office's lessons list.
type AdminSession struct {
	Session
	Teacher Person `json:"teacher"`
	Office  Office `json:"office"`
}

// AdminWaiting is a request waiting for a time, in the office's list.
type AdminWaiting struct {
	Waiting
	Teacher Person   `json:"teacher"`
	Topic   TopicRef `json:"topic"`
}

// Lessons is the office's view of the lessons of its branches.
type Lessons struct {
	Sessions []AdminSession `json:"sessions"`
	Waiting  []AdminWaiting `json:"waiting"`
}

// Lessons lists the sessions starting in [since, until) and the requests
// waiting, in the admin's branches (one support teacher's, when teacher > 0).
func (s *Service) Lessons(ctx context.Context, sc scope.Offices, since, until time.Time, teacher int32) (Lessons, error) {
	q := supportdb.New(s.pool)
	if err := s.closeOldNow(ctx); err != nil {
		return Lessons{}, err
	}
	topics, err := allTopics(ctx, q)
	if err != nil {
		return Lessons{}, err
	}
	rows, err := q.AdminSessions(ctx, supportdb.AdminSessionsParams{AllOffices: sc.All, OfficeIds: sc.List(), Since: ts(since), Until: ts(until), TeacherID: teacher})
	if err != nil {
		return Lessons{}, err
	}
	out := Lessons{Sessions: make([]AdminSession, 0, len(rows)), Waiting: []AdminWaiting{}}
	sessionIDs := make([]pgtype.UUID, len(rows))
	coming := []planned{}
	for i, r := range rows {
		sessionIDs[i] = r.ID
		if r.Status == SessionScheduled {
			coming = append(coming, plannedOf(r.ID, r.TeacherID, r.StartsAt, r.EndsAt))
		}
	}
	in, err := s.seatsOf(ctx, q, sessionIDs, coming)
	if err != nil {
		return Lessons{}, err
	}
	for _, r := range rows {
		ss := AdminSession{Session: Session{ID: uuidString(r.ID), Topic: topics[r.TopicID], StartsAt: r.StartsAt.Time.UTC(), EndsAt: r.EndsAt.Time.UTC(),
			Capacity: int(r.Capacity), Room: r.Room, MeetingLink: r.MeetingLink, Note: r.Note, Open: r.Open, Status: r.Status,
			CancelReason: r.CancelReason},
			Teacher: Person{r.TeacherID, name(r.TeacherFirst, r.TeacherLast)}, Office: Office{r.OfficeID, r.OfficeName}}
		in.fill(&ss.Session, r.ID)
		out.Sessions = append(out.Sessions, ss)
	}
	waiting, err := q.AdminWaiting(ctx, supportdb.AdminWaitingParams{AllOffices: sc.All, OfficeIds: sc.List(), TeacherID: teacher})
	if err != nil {
		return Lessons{}, err
	}
	for _, w := range waiting {
		out.Waiting = append(out.Waiting, AdminWaiting{Waiting: Waiting{ID: uuidString(w.ID), Student: Person{w.StudentClientID, name(w.FirstName, w.LastName)},
			Note: w.Note, CreatedAt: w.CreatedAt.Time.UTC()}, Teacher: Person{w.TeacherID, name(w.TeacherFirst, w.TeacherLast)},
			Topic: TopicRef{w.TopicID, w.Subject, w.TopicName}})
	}
	return out, nil
}

// holdSessionTeacher holds a session's teacher and locks their support record before the session is locked
// (the order of lockTeacher).
func holdSessionTeacher(ctx context.Context, tx pgx.Tx, q *supportdb.Queries, id string) error {
	uid, ok := parseUUID(id)
	if !ok {
		return ErrNotFound
	}
	teacher, err := q.SessionTeacher(ctx, uid)
	if err != nil {
		return err // no rows: not found
	}
	if _, err := people.HoldTeacher(ctx, tx, teacher); err != nil && !errors.Is(err, people.ErrNotFound) {
		return err
	}
	_, err = q.LockSupportTeacher(ctx, teacher)
	return err
}

// AdminCancelSession is the office cancelling a session of its branches.
func (s *Service) AdminCancelSession(ctx context.Context, sc scope.Offices, id, reason string) error {
	reason, err := trimmed(reason, reasonMax, "the reason")
	if err != nil {
		return err
	}
	return postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		if err := holdSessionTeacher(ctx, tx, q, id); err != nil {
			return err
		}
		row, err := s.sessionFor(ctx, q, 0, id, sc.Has)
		if err != nil {
			return err
		}
		return s.cancelSession(ctx, q, row, "admin", "the office", reason)
	})
}

package homework

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/homework/homeworkdb"
	"github.com/nazacd/makonbook-api/internal/lessons"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/postgres"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
)

// Support teachers attached to teachers (spec 43.2). Each teacher has at most
// one support teacher, a support teacher serves several; an admin of the
// support teacher's branch attaches and detaches (the support right). Two
// teachers of one support teacher must not have lessons starting less than
// ClashWindow apart on a weekday (the support teacher is in each lesson's
// first minutes): attaching is refused then, and a schedule change in
// HolliHop that makes one tells the managers once (ScanClashes).

// Overlap is two lessons of two teachers that start too close.
type Overlap struct {
	Weekdays string `json:"weekdays"` // "Mon, Wed"
	A        Slot   `json:"a"`
	B        Slot   `json:"b"`
}

// Slot is a teacher's weekly lesson.
type Slot struct {
	Teacher Person `json:"teacher"`
	Group   Group  `json:"group"`
	Starts  string `json:"starts"` // "14:00", school time
}

// slot is a schedule item of a teacher, as the clash check reads it.
type slot struct {
	teacher, group int32
	groupName      string
	office         string
	weekdays       int16
	begin          time.Duration
	from, to       time.Time // zero: open-ended
}

func (s *Service) slots(ctx context.Context, q *homeworkdb.Queries, teachers []int32) ([]slot, error) {
	rows, err := q.Slots(ctx, homeworkdb.SlotsParams{TeacherIds: teachers, Today: date(s.today())})
	if err != nil {
		return nil, err
	}
	var out []slot
	for _, r := range rows {
		if !lessons.AttendanceEnabled(r.LearningType, r.Office) {
			continue // no check of an online or an individual lesson: no clash
		}
		for _, t := range r.TeacherIds {
			if !slices.Contains(teachers, t) {
				continue
			}
			sl := slot{teacher: t, group: r.GroupID, groupName: r.GroupName, office: r.Office, weekdays: r.Weekdays,
				begin: time.Duration(r.BeginTime.Microseconds) * time.Microsecond}
			if r.BeginDate.Valid {
				sl.from = r.BeginDate.Time
			}
			if r.EndDate.Valid {
				sl.to = r.EndDate.Time
			}
			out = append(out, sl)
		}
	}
	return out, nil
}

// clashes are the overlaps between teacher a's slots and teacher b's: the
// same weekday, dates that meet, starts less than ClashWindow apart, two
// different groups.
func clashes(slots []slot, a, b int32, names map[int32]string) []Overlap {
	var out []Overlap
	for _, x := range slots {
		if x.teacher != a {
			continue
		}
		for _, y := range slots {
			if y.teacher != b || x.group == y.group || x.weekdays&y.weekdays == 0 {
				continue
			}
			if (!x.to.IsZero() && !y.from.IsZero() && x.to.Before(y.from)) || (!y.to.IsZero() && !x.from.IsZero() && y.to.Before(x.from)) {
				continue
			}
			d := x.begin - y.begin
			if d < 0 {
				d = -d
			}
			if d >= ClashWindow {
				continue
			}
			out = append(out, Overlap{Weekdays: daysOf(x.weekdays & y.weekdays),
				A: Slot{Teacher: Person{a, names[a]}, Group: Group{ID: x.group, Name: x.groupName, Office: x.office}, Starts: hhmm(x.begin)},
				B: Slot{Teacher: Person{b, names[b]}, Group: Group{ID: y.group, Name: y.groupName, Office: y.office}, Starts: hhmm(y.begin)}})
		}
	}
	return out
}

func hhmm(d time.Duration) string {
	m := int(d / time.Minute)
	return fmt.Sprintf("%02d:%02d", m/60, m%60)
}

func (s *Service) names(ctx context.Context, q *homeworkdb.Queries, ids []int32) (map[int32]string, error) {
	rows, err := q.TeacherNames(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := map[int32]string{}
	for _, r := range rows {
		out[r.ID] = name(r.FirstName, r.LastName)
	}
	return out, nil
}

// ClashError is attaching refused for the lessons that would clash.
type ClashError struct{ Overlaps []Overlap }

func (e *ClashError) Error() string {
	o := e.Overlaps[0]
	return fmt.Sprintf("%s and %s have lessons too close together for one support teacher: %s at %s (%s) and %s (%s)",
		o.A.Teacher.Name, o.B.Teacher.Name, o.Weekdays, o.A.Starts, o.A.Group.Name, o.B.Starts, o.B.Group.Name)
}

// AttachedTeacher is a teacher a support teacher serves.
type AttachedTeacher struct {
	Teacher    Person    `json:"teacher"`
	Employed   bool      `json:"employed"`
	AttachedBy string    `json:"attached_by"`
	AttachedAt time.Time `json:"attached_at"`
}

// supportInScope reads a support teacher of the admin's branches.
func (s *Service) supportInScope(ctx context.Context, q *homeworkdb.Queries, sc scope.Offices, id int32) (homeworkdb.SupportTeacherRow, error) {
	st, err := q.SupportTeacher(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return st, ErrNotFound
	}
	if err != nil {
		return st, err
	}
	if !sc.Has(st.OfficeID) {
		return st, ErrNotFound
	}
	return st, nil
}

// Attached lists the teachers a support teacher (of the admin's branches) serves.
func (s *Service) Attached(ctx context.Context, sc scope.Offices, support int32) ([]AttachedTeacher, error) {
	q := homeworkdb.New(s.pool)
	if _, err := s.supportInScope(ctx, q, sc, support); err != nil {
		return nil, err
	}
	rows, err := q.Attached(ctx, support)
	if err != nil {
		return nil, err
	}
	out := make([]AttachedTeacher, 0, len(rows))
	for _, r := range rows {
		out = append(out, AttachedTeacher{Teacher: Person{r.TeacherID, name(r.FirstName, r.LastName)}, Employed: r.Employed,
			AttachedBy: r.AttachedBy, AttachedAt: r.AttachedAt.Time})
	}
	return out, nil
}

// holdBoth holds a support teacher and a teacher they serve, the smaller id
// first, before anything else is locked (people.HoldTeacher). ErrNotFound: an
// account joined to its HolliHop card at this moment, or someone gone.
func holdBoth(ctx context.Context, tx pgx.Tx, support, teacher int32) error {
	for _, id := range []int32{min(support, teacher), max(support, teacher)} {
		if held, err := people.HoldTeacher(ctx, tx, id); errors.Is(err, people.ErrNotFound) || (err == nil && held != id) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
	}
	return nil
}

// Attach attaches a teacher to a support teacher: refused when the teacher
// has another (409 support_attached: detach them there first), or when
// their lessons would clash with another of the support teacher's teachers
// (409 lesson_clash, with the lessons).
func (s *Service) Attach(ctx context.Context, sc scope.Offices, by string, support, teacher int32) ([]AttachedTeacher, error) {
	q := homeworkdb.New(s.pool)
	st, err := s.supportInScope(ctx, q, sc, support)
	if err != nil {
		return nil, err
	}
	if !st.Employed || !st.Active {
		return nil, &StateError{CodeNotEmployed, "this support teacher is turned off or no longer works here"}
	}
	t, err := q.Teacher(ctx, teacher)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, &InputError{"no such teacher"}
	}
	if err != nil {
		return nil, err
	}
	if !t.Employed {
		return nil, &InputError{"this teacher no longer works here"}
	}
	if teacher == support {
		return nil, &InputError{"a support teacher can't be their own support teacher"}
	}
	if !sc.All {
		offices, err := q.TeacherOffices(ctx, homeworkdb.TeacherOfficesParams{TeacherID: teacher, Today: date(s.today())})
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(offices, sc.Has) {
			return nil, &InputError{"this teacher teaches no group of your branches"}
		}
	}
	if cur, err := q.SupportOf(ctx, teacher); err == nil {
		if cur.SupportTeacherID == support {
			return s.Attached(ctx, sc, support)
		}
		return nil, &StateError{CodeAttached, fmt.Sprintf("%s already has a support teacher: %s. Detach them there first.",
			name(t.FirstName, t.LastName), name(cur.FirstName, cur.LastName))}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	others, err := q.Attached(ctx, support)
	if err != nil {
		return nil, err
	}
	ids := []int32{teacher}
	for _, o := range others {
		ids = append(ids, o.TeacherID)
	}
	all, err := s.slots(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	names, err := s.names(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	var found []Overlap
	for _, o := range others {
		found = append(found, clashes(all, teacher, o.TeacherID, names)...)
	}
	if len(found) > 0 {
		return nil, &ClashError{Overlaps: found}
	}
	if err := postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := homeworkdb.New(tx)
		if err := holdBoth(ctx, tx, support, teacher); err != nil {
			return err
		}
		n, err := q.Attach(ctx, homeworkdb.AttachParams{TeacherID: teacher, SupportTeacherID: support, AttachedBy: by})
		if err != nil {
			return err
		}
		if n == 0 { // attached elsewhere, or the support teacher switched off, at the same moment
			return &StateError{CodeAttached, "this just changed: look again"}
		}
		return q.LogSupport(ctx, homeworkdb.LogSupportParams{SupportTeacherID: support, ByName: by, Action: "attached", TeacherID: teacher})
	}); err != nil {
		return nil, err
	}
	if err := s.Plan(ctx); err != nil {
		s.log.Warn("homework: plan the checks after attaching", "err", err)
	}
	return s.Attached(ctx, sc, support)
}

// Detach detaches a teacher from a support teacher, who can no longer mark
// or read their checks. Today's checks nothing was marked in go; one with
// marks waits for the support teacher attached next.
func (s *Service) Detach(ctx context.Context, sc scope.Offices, by string, support, teacher int32) ([]AttachedTeacher, error) {
	q := homeworkdb.New(s.pool)
	if _, err := s.supportInScope(ctx, q, sc, support); err != nil {
		return nil, err
	}
	if err := postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := homeworkdb.New(tx)
		if err := holdBoth(ctx, tx, support, teacher); err != nil {
			return err
		}
		n, err := q.Detach(ctx, homeworkdb.DetachParams{TeacherID: teacher, SupportTeacherID: support})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		return q.LogSupport(ctx, homeworkdb.LogSupportParams{SupportTeacherID: support, ByName: by, Action: "detached", TeacherID: teacher})
	}); err != nil {
		return nil, err
	}
	if err := s.Plan(ctx); err != nil {
		s.log.Warn("homework: plan the checks after detaching", "err", err)
	}
	return s.Attached(ctx, sc, support)
}

// Candidate is a teacher an admin may attach.
type Candidate struct {
	Teacher Person `json:"teacher"`
	// SupportTeacherID: their support teacher now, if any.
	SupportTeacherID *int32 `json:"support_teacher_id"`
}

// Candidates finds working teachers of the admin's branches by name.
func (s *Service) Candidates(ctx context.Context, sc scope.Offices, query string) ([]Candidate, error) {
	query = strings.TrimSpace(query)
	if len([]rune(query)) > 60 {
		query = string([]rune(query)[:60])
	}
	rows, err := homeworkdb.New(s.pool).AttachCandidates(ctx, homeworkdb.AttachCandidatesParams{Today: date(s.today()),
		AllOffices: sc.All, OfficeIds: sc.List(), Query: query})
	if err != nil {
		return nil, err
	}
	out := make([]Candidate, 0, len(rows))
	for _, r := range rows {
		c := Candidate{Teacher: Person{r.ID, name(r.FirstName, r.LastName)}}
		if r.SupportTeacherID != 0 {
			id := r.SupportTeacherID
			c.SupportTeacherID = &id
		}
		out = append(out, c)
	}
	return out, nil
}

// ScanClashes looks for clashes a schedule change made among the teachers of
// each support teacher (after every HolliHop sync): a new one is told to the
// managers once (the admins' chat), and again when a new overlap (two groups
// on a weekday) joins it; one gone is resolved. It returns how many are told.
func (s *Service) ScanClashes(ctx context.Context) (int, error) {
	q := homeworkdb.New(s.pool)
	atts, err := q.LiveAttachments(ctx)
	if err != nil {
		return 0, err
	}
	bySupport := map[int32][]int32{}
	var teachers []int32
	for _, a := range atts {
		if people.IsDemo(a.SupportTeacherID) {
			continue // nothing for the managers
		}
		bySupport[a.SupportTeacherID] = append(bySupport[a.SupportTeacherID], a.TeacherID)
		teachers = append(teachers, a.TeacherID)
	}
	all, err := s.slots(ctx, q, teachers)
	if err != nil {
		return 0, err
	}
	names, err := s.names(ctx, q, append(teachers, keys(bySupport)...))
	if err != nil {
		return 0, err
	}
	open, err := q.OpenClashes(ctx)
	if err != nil {
		return 0, err
	}
	stillOpen := map[int64]bool{}
	var fresh []homeworkdb.SupportClash
	for _, support := range keys(bySupport) {
		ts := bySupport[support]
		slices.Sort(ts)
		for i, a := range ts {
			for _, b := range ts[i+1:] {
				found := clashes(all, a, b, names)
				if len(found) == 0 {
					continue
				}
				detail, _ := json.Marshal(found)
				row, err := q.UpsertClash(ctx, homeworkdb.UpsertClashParams{SupportTeacherID: support, TeacherA: a, TeacherB: b, Detail: detail})
				if err != nil {
					return 0, err
				}
				stillOpen[row.ID] = true
				now := overlapKeys(found)
				told := slices.DeleteFunc(slices.Clone(row.Told), func(k string) bool { return !slices.Contains(now, k) })
				if slices.ContainsFunc(now, func(k string) bool { return !slices.Contains(told, k) }) {
					fresh = append(fresh, row)
				} else if len(told) < len(row.Told) { // an overlap gone: told again if it comes back
					if err := q.ClashTold(ctx, homeworkdb.ClashToldParams{ID: row.ID, Told: told}); err != nil {
						return 0, err
					}
				}
			}
		}
	}
	var gone []int64
	for _, c := range open {
		if !stillOpen[c.ID] {
			gone = append(gone, c.ID)
		}
	}
	if len(gone) > 0 {
		if err := q.ResolveClashes(ctx, gone); err != nil {
			return 0, err
		}
	}
	if len(fresh) == 0 || s.notifier == nil {
		return len(fresh), nil
	}
	var b strings.Builder
	b.WriteString("Support teachers: lessons that now clash (a HolliHop schedule change). One support teacher can't be at both:\n")
	told := map[int64][]string{}
	for _, c := range fresh {
		var found []Overlap
		_ = json.Unmarshal(c.Detail, &found)
		fmt.Fprintf(&b, "- %s serves %s and %s:", names[c.SupportTeacherID], names[c.TeacherA], names[c.TeacherB])
		for _, o := range found {
			fmt.Fprintf(&b, " %s %s %s / %s %s;", o.Weekdays, o.A.Starts, o.A.Group.Name, o.B.Starts, o.B.Group.Name)
		}
		b.WriteString("\n")
		told[c.ID] = overlapKeys(found)
	}
	if s.adminURL != "" {
		b.WriteString("Change the support teachers in the panel: " + s.adminURL + "/support/clashes")
	}
	if err := s.notifier.Notify(ctx, b.String()); err != nil {
		return len(fresh), fmt.Errorf("tell the managers about clashes: %w", err) // told next time
	}
	for id, keys := range told {
		if err := q.ClashTold(ctx, homeworkdb.ClashToldParams{ID: id, Told: keys, Alerted: true}); err != nil {
			return len(fresh), err
		}
	}
	return len(fresh), nil
}

// overlapKeys names each overlap of a pair of teachers: the two groups and
// one weekday ("100/200/Mon"). A lesson moved a little that still clashes on
// the same day is the same overlap.
func overlapKeys(found []Overlap) []string {
	var out []string
	for _, o := range found {
		for _, d := range strings.Split(o.Weekdays, ", ") {
			if k := fmt.Sprintf("%d/%d/%s", o.A.Group.ID, o.B.Group.ID, d); !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
	}
	return out
}

func keys[V any](m map[int32]V) []int32 {
	out := make([]int32, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// Clash is two teachers of one support teacher with lessons too close.
type Clash struct {
	ID             int64      `json:"id"`
	SupportTeacher Person     `json:"support_teacher"`
	Office         string     `json:"office"`
	Teachers       []Person   `json:"teachers"`
	Overlaps       []Overlap  `json:"overlaps"`
	FoundAt        time.Time  `json:"found_at"`
	AlertedAt      *time.Time `json:"alerted_at"`
	ResolvedAt     *time.Time `json:"resolved_at"`
}

// Clashes lists the clashes of the admin's branches' support teachers: open
// ones first, then those resolved in the last 30 days.
func (s *Service) Clashes(ctx context.Context, sc scope.Offices) ([]Clash, error) {
	q := homeworkdb.New(s.pool)
	rows, err := q.AdminClashes(ctx, homeworkdb.AdminClashesParams{AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return nil, err
	}
	var ids []int32
	for _, r := range rows {
		ids = append(ids, r.SupportTeacherID, r.TeacherA, r.TeacherB)
	}
	names, err := s.names(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	out := make([]Clash, 0, len(rows))
	for _, r := range rows {
		c := Clash{ID: r.ID, SupportTeacher: Person{r.SupportTeacherID, names[r.SupportTeacherID]}, Office: r.OfficeName,
			Teachers: []Person{{r.TeacherA, names[r.TeacherA]}, {r.TeacherB, names[r.TeacherB]}}, Overlaps: []Overlap{},
			FoundAt: r.FoundAt.Time, AlertedAt: timep(r.AlertedAt), ResolvedAt: timep(r.ResolvedAt)}
		_ = json.Unmarshal(r.Detail, &c.Overlaps)
		out = append(out, c)
	}
	return out, nil
}

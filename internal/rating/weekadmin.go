package rating

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/admin"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/platform/postgres"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
	"github.com/nazacd/makonbook-api/internal/push"
	"github.com/nazacd/makonbook-api/internal/rating/ratingdb"
)

// The weekly ratings for the admins (spec 29.12): from which Monday, and a
// week's state by group and teacher.

// ErrWeeklyStarted: weekly ratings have begun, the Monday stays.
var ErrWeeklyStarted = errors.New("rating: weekly ratings have begun")

// SaveWeeklyFrom sets the Monday weekly ratings begin on, or takes it back
// (nil). Only a Monday still to come, and only until it comes: what is past
// is settled by one rule, and never by the other too.
func (s *Service) SaveWeeklyFrom(ctx context.Context, by string, from *time.Time, now time.Time) (Settings, error) {
	today := s.today(now)
	err := postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := ratingdb.New(tx)
		cur, err := q.LockWeeklyFrom(ctx)
		if err != nil {
			return err
		}
		if cur.Valid && !cur.Time.After(today) {
			if from != nil && from.Equal(cur.Time) {
				return nil
			}
			return ErrWeeklyStarted
		}
		if from != nil && (from.Weekday() != time.Monday || !from.After(today)) {
			return &InputError{"weekly ratings begin on a Monday still to come"}
		}
		p := ratingdb.SaveWeeklyFromParams{UpdatedBy: by}
		if from != nil {
			p.WeeklyFrom = date(*from)
		}
		return q.SaveWeeklyFrom(ctx, p)
	})
	if err != nil {
		return Settings{}, err
	}
	s.forget()
	return s.settings(ctx)
}

// NotCounted is why a week isn't counted: nothing is due, nobody is fined.
type NotCounted struct {
	Reason string `json:"reason"` // week_off, days_unknown, worker_down; a group's also teachers_unknown
	Note   string `json:"note"`   // the office's, of a week off
}

func notCounted(reason pgtype.Text, note string) *NotCounted {
	if !reason.Valid {
		return nil
	}
	return &NotCounted{reason.String, note}
}

// WeekOff is the office's mark on a week: a holiday, of a branch or the school.
type WeekOff struct {
	OfficeID *int32 `json:"office_id"` // null: the whole school
	Office   string `json:"office"`
	Reason   string `json:"reason"`
	By       string `json:"by"`
	// Missing are the ratings due and not given that count again when this
	// mark is taken back (0 while another mark covers them).
	Missing int `json:"missing"`
	// NoFines: taking it back now would fine nobody, because the teachers were
	// told that the week is off; Fined: how many of Missing would become fines.
	NoFines bool `json:"no_fines"`
	Fined   int  `json:"fined"`
	// Otherwise: why the week isn't counted all the same when the mark is taken
	// back; null: it is.
	Otherwise *string `json:"otherwise"`
	// CanTakeBack: until TakeBackFor after the usual settling.
	CanTakeBack bool `json:"can_take_back"`
}

// WeekOffChange is a mark, or the taking back of one: who, when and why.
type WeekOffChange struct {
	OfficeID *int32    `json:"office_id"`
	Office   string    `json:"office"`
	Off      bool      `json:"off"` // marked; false: taken back
	Reason   string    `json:"reason"`
	By       string    `json:"by"`
	At       time.Time `json:"at"`
	// Students not rated whom nobody is fined for because of this mark (and of
	// taking it back too late); 0 until the week is settled.
	Students int `json:"students"`
}

// MarkWeekOff marks the week day is in as off, for a branch or (office nil)
// the whole school: nobody is asked for it or fined. For a week to come, this
// one, or the one just past until it is settled (ErrClosed after).
func (s *Service) MarkWeekOff(ctx context.Context, sc scope.Offices, by string, day, now time.Time, office *int32, reason string) error {
	return s.changeWeekOff(ctx, sc, by, day, now, office, true, reason)
}

// UnmarkWeekOff takes the mark back: the week is counted, at its usual time, or
// at the worker's next round when that has passed. While the week is open its
// teachers are told. Nobody is fined for a week they were told is off
// (toldOff). ErrNotFound if there was none, ErrClosed TakeBackFor after the usual
// time.
func (s *Service) UnmarkWeekOff(ctx context.Context, sc scope.Offices, by string, day, now time.Time, office *int32, reason string) error {
	return s.changeWeekOff(ctx, sc, by, day, now, office, false, reason)
}

func (s *Service) changeWeekOff(ctx context.Context, sc scope.Offices, by string, day, now time.Time, office *int32, off bool, reason string) error {
	if office == nil && !sc.All || office != nil && !sc.Has(*office) {
		return ErrNotFound
	}
	reason = cleanText(reason)
	if n := utf8.RuneCountInString(reason); n == 0 || n > 220 {
		return &InputError{"say why, in at most 220 characters"}
	}
	cfg, err := s.freshSettings(ctx)
	if err != nil {
		return err
	}
	sp := s.spanOf(monday(day), cfg)
	switch {
	case !cfg.weekly(sp.week):
		return ErrWeeklyOff
	case sp.week.After(s.today(now).AddDate(1, 0, 0)):
		return &InputError{"at most a year ahead"}
	}
	var of pgtype.Int4
	if office != nil {
		of = pgtype.Int4{Int32: *office, Valid: true}
	}
	week := date(sp.week)
	return postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := ratingdb.New(tx)
		if office != nil {
			if ok, err := q.OfficeExists(ctx, *office); err != nil {
				return err
			} else if !ok {
				return ErrNotFound
			}
		}
		// Never in the middle of the week's settling (decideWeek).
		if err := q.LockWeek(ctx, ratingdb.LockWeekParams{Week: week}); err != nil {
			return err
		}
		w, err := q.GetWeek(ctx, week)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if off {
			if w.DecidedAt.Valid {
				return ErrClosed
			}
			err = q.MarkWeekOff(ctx, ratingdb.MarkWeekOffParams{Week: week, OfficeID: of, Reason: reason, CreatedBy: by})
		} else {
			if !canTakeBack(w, sp, now) {
				return ErrClosed
			}
			var n int64
			if n, err = q.UnmarkWeekOff(ctx, ratingdb.UnmarkWeekOffParams{Week: week, OfficeID: of}); err == nil && n == 0 {
				return ErrNotFound
			}
			if err == nil && w.DecidedAt.Valid {
				err = reopenWeek(ctx, q, week, of, w.NotCounted)
			}
		}
		if err != nil {
			return err
		}
		if err := q.LogWeekOff(ctx, ratingdb.LogWeekOffParams{Week: week, OfficeID: of, Off: off, Reason: reason, ByName: by, At: pgtype.Timestamptz{Time: now, Valid: true}}); err != nil || off {
			return err
		}
		return s.tellCountsAfterAll(ctx, tx, sp, of, now)
	})
}

// toldOff says for which groups the teachers had been told that the week is off:
// a mark of theirs stood when the week closed, or was taken back less than
// TimeToRate before. For those nobody is fined, whatever becomes of the mark.
// One made only after the week had closed told nobody anything.
func toldOff(ctx context.Context, q *ratingdb.Queries, sp span, groups []*weekGroup) error {
	log, err := q.WeekOffLog(ctx, date(sp.week))
	if err != nil {
		return err
	}
	for _, g := range groups {
		g.noFines = stoodInTheEnd(log, pgtype.Int4{}, sp, time.Time{}) || (g.OfficeID.Valid && stoodInTheEnd(log, g.OfficeID, sp, time.Time{}))
	}
	return nil
}

// stoodInTheEnd: a mark for the office (or the school) stood when the week
// closed or in its last day, by the log (newest first). until: when one that
// stands still would be taken back; zero: it stays.
func stoodInTheEnd(log []ratingdb.WeekOffLogRow, office pgtype.Int4, sp span, until time.Time) bool {
	late := sp.closesAt.Add(-TimeToRate)
	var from time.Time // of the mark that stands
	for i := len(log) - 1; i >= 0; i-- {
		l := log[i]
		switch {
		case l.OfficeID != office:
		case l.Off:
			if from.IsZero() {
				from = l.At.Time
			}
		default:
			if !from.IsZero() && from.Before(sp.closesAt) && l.At.Time.After(late) {
				return true
			}
			from = time.Time{}
		}
	}
	return !from.IsZero() && from.Before(sp.closesAt) && (until.IsZero() || until.After(late))
}

// offMark is a mark as a week off that stands, or that was taken back too late
// for its missing ratings to be fined.
type offMark struct {
	office   pgtype.Int4
	name     string
	by, back string // who marked it, and who took it back ("": it stands)
	from     time.Time
	entries  []int          // of the log
	students map[int32]bool // not rated, whom nobody is fined for because of it
}

func (m *offMark) whose() string {
	if !m.office.Valid {
		return "the whole school"
	}
	return m.name
}

// offMarks are the marks of a week that let somebody off or may, oldest first,
// with the students whose missing ratings aren't fined because of each. Where
// two cover a branch it is the older one's.
func offMarks(ctx context.Context, q *ratingdb.Queries, log []ratingdb.WeekOffLogRow, sp span, sc scope.Offices) ([]*offMark, error) {
	var out []*offMark
	stands := map[pgtype.Int4]*offMark{}
	for i := len(log) - 1; i >= 0; i-- {
		l, m := log[i], stands[log[i].OfficeID]
		switch {
		case l.Off && m == nil:
			stands[l.OfficeID] = &offMark{office: l.OfficeID, name: l.Office, by: l.ByName, from: l.At.Time, entries: []int{i}, students: map[int32]bool{}}
		case l.Off: // marked again
			m.by, m.entries = l.ByName, append(m.entries, i)
		case m != nil:
			delete(stands, l.OfficeID)
			if m.from.Before(sp.closesAt) && l.At.Time.After(sp.closesAt.Add(-TimeToRate)) {
				m.back, m.entries = l.ByName, append(m.entries, i)
				out = append(out, m)
			}
		}
	}
	for _, m := range stands {
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b *offMark) int {
		return cmp.Or(a.from.Compare(b.from), cmp.Compare(a.office.Int32, b.office.Int32))
	})
	if len(out) == 0 {
		return nil, nil
	}
	rows, err := q.WeekUnfined(ctx, ratingdb.WeekUnfinedParams{Week: date(sp.week), AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if i := slices.IndexFunc(out, func(m *offMark) bool { return !m.office.Valid || m.office == r.OfficeID }); i >= 0 {
			out[i].students[r.StudentClientID] = true
		}
	}
	return out, nil
}

// tellCountsAfterAll tells the teachers of the groups a mark covered that the
// week counts after all, while it is open: until when they can rate it.
func (s *Service) tellCountsAfterAll(ctx context.Context, tx pgx.Tx, sp span, office pgtype.Int4, now time.Time) error {
	today := s.today(now)
	if sp.state(today, now) != WeekOpen {
		return nil
	}
	q := ratingdb.New(tx)
	ids, err := q.RequiredGroups(ctx)
	if err != nil {
		return err
	}
	groups, err := s.loadWeek(ctx, q, ids, sp.week, today)
	if err != nil {
		return err
	}
	if err := toldOff(ctx, q, sp, groups); err != nil {
		return err
	}
	names, fines, missing := map[int32][]string{}, map[int32]bool{}, map[int32]bool{}
	for _, g := range groups {
		if (office.Valid && g.OfficeID != office) || g.notCounted() != nil || len(g.lessons) == 0 {
			continue
		}
		teachers, err := q.ActiveTeachers(ctx, g.teachers)
		if err != nil {
			return err
		}
		for _, t := range teachers {
			names[t] = append(names[t], g.Name)
			if _, _, n := g.counts(); n > 0 {
				missing[t], fines[t] = true, fines[t] || !g.noFines
			}
		}
	}
	for t, of := range names {
		until := sp.closesOn.Format("Monday")
		if sp.closesOn.Sub(today) >= 7*24*time.Hour {
			until = sp.closesOn.Format("2 January")
		}
		body := fmt.Sprintf("The week of %s is not a week off any more for %s.", weekWords(sp.week), andList(of))
		switch {
		case !missing[t]: // nothing to do: just so that they know
		case fines[t]:
			body += " Please rate your students until " + until + ", 23:59."
		default:
			body += " You can rate your students until " + until + ", 23:59. Nobody is fined for this week."
		}
		if _, err := push.Notify(ctx, tx, push.Notice{PersonKind: push.KindTeacher, PersonID: t, Kind: "rating", Link: "/rating",
			Title: "This week counts after all", Body: body, Expires: sp.closesAt}); err != nil {
			return err
		}
	}
	return nil
}

func andList(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// canTakeBack: a mark can be taken back while the week isn't being settled,
// and TakeBackFor after its usual time at most.
func canTakeBack(w ratingdb.RatingWeek, sp span, now time.Time) bool {
	return w.DecidedAt.Valid == w.SettledAt.Valid && now.Before(sp.acceptsTill.Add(TakeBackFor))
}

// reopenWeek has a week that was settled as off settled again, where no other
// mark covers it any more, and the admins told of it again.
func reopenWeek(ctx context.Context, q *ratingdb.Queries, week pgtype.Date, office pgtype.Int4, why pgtype.Text) error {
	offs, err := q.WeeksOff(ctx, week)
	if err != nil {
		return err
	}
	for _, o := range offs {
		if !o.OfficeID.Valid {
			return nil // the whole school is off still
		}
	}
	n, err := q.ReopenWeekRows(ctx, ratingdb.ReopenWeekRowsParams{Week: week, OfficeID: office})
	if err != nil {
		return err
	}
	if n == 0 && why.String != SkipWeekOff {
		return nil // nothing was let off by this mark
	}
	if err := q.ReopenWeek(ctx, week); err != nil {
		return err
	}
	return q.ForgetWeekReport(ctx, week)
}

// AdminWeek is GET /v1/admin/rating/weeks: a week in the admin's branches.
type AdminWeek struct {
	On         bool    `json:"on"` // rated as a whole; off: by lesson
	WeeklyFrom *string `json:"weekly_from"`
	WeekLimits
	ThisWeek string `json:"this_week"`
	State    string `json:"state"`
	// SettlesAt is when the missed ratings become fines.
	SettlesAt time.Time `json:"settles_at"`
	// NotCounted: why the week isn't counted for the whole school, as far as
	// is known (its figures are 0 then); null: it is.
	NotCounted *NotCounted `json:"not_counted"`
	// WaitingUntil: the usual time has passed, and the week waits until then for
	// HolliHop's lesson days to be read; null: it doesn't.
	WaitingUntil *time.Time `json:"waiting_until"`
	// Off are the marks of the week as off, OffLog every mark and taking back,
	// newest first; CanMarkOff: it isn't settled yet.
	Off        []WeekOff       `json:"off"`
	OffLog     []WeekOffChange `json:"off_log"`
	CanMarkOff bool            `json:"can_mark_off"`
	WeekCounts
	Fines    int                `json:"fines"`
	OpenUZS  int64              `json:"open_uzs"` // not waived
	Groups   []AdminWeekGroup   `json:"groups"`
	Teachers []AdminWeekTeacher `json:"teachers"`
}

// AdminWeekGroup is a group with a lesson that week.
type AdminWeekGroup struct {
	ID       int32  `json:"id"`
	Name     string `json:"name"`
	Office   string `json:"office"`
	Required bool   `json:"required"`
	State    string `json:"state"`
	Settled  bool   `json:"settled"`
	// NotCounted: why the group's week isn't counted; null: it is.
	NotCounted *string  `json:"not_counted"`
	Lessons    []string `json:"lessons"`
	Teachers   []string `json:"teachers"`
	WeekCounts
	// NoFines: the teachers were told that the week was off, so nobody is
	// fined, also when it is counted.
	NoFines         bool             `json:"no_fines"`
	MissingStudents []MissingStudent `json:"missing_students"`
}

// MissingStudent has no rating that was due; the fine once it is settled.
type MissingStudent struct {
	ClientID int32       `json:"client_id"`
	Name     string      `json:"name"`
	Fine     *WeekedFine `json:"fine"`
}

type WeekedFine struct {
	ID        int64  `json:"id"`
	AmountUZS int    `json:"amount_uzs"`
	Status    string `json:"status"` // open | waived
}

// AdminWeekTeacher is a teacher's week over their groups. A student shared by
// several teachers counts for each; OpenUZS is their share of the fines.
type AdminWeekTeacher struct {
	ID      int32  `json:"id"`
	Name    string `json:"name"`
	Groups  int    `json:"groups"`
	Rated   int    `json:"rated"` // of those due
	Due     int    `json:"due"`
	Missing int    `json:"missing"`
	OpenUZS int64  `json:"open_uzs"`
}

// AdminWeek reads the week day is in for the admin's branches: every group
// with a lesson in it. A settled group's week is as it was settled; the
// others as they stand now.
func (s *Service) AdminWeek(ctx context.Context, sc scope.Offices, day, now time.Time) (AdminWeek, error) {
	cfg, err := s.settings(ctx)
	if err != nil {
		return AdminWeek{}, err
	}
	today := s.today(now)
	sp := s.spanOf(monday(day), cfg)
	out := AdminWeek{On: cfg.weekly(sp.week), WeeklyFrom: cfg.WeeklyFrom, WeekLimits: sp.limits(), ThisWeek: monday(today).Format(dayLayout), State: sp.state(today, now),
		SettlesAt: sp.acceptsTill.UTC(), Off: []WeekOff{}, OffLog: []WeekOffChange{}, Groups: []AdminWeekGroup{}, Teachers: []AdminWeekTeacher{}}
	if !out.On {
		return out, nil
	}
	q := ratingdb.New(s.pool)
	if err := s.adminWeekSkip(ctx, q, sc, sp, now, &out); err != nil {
		return AdminWeek{}, err
	}
	ids, err := q.AdminWeekGroups(ctx, ratingdb.AdminWeekGroupsParams{Week: date(sp.week), AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return AdminWeek{}, err
	}
	groups, err := s.loadWeek(ctx, q, ids, sp.week, today)
	if err != nil {
		return AdminWeek{}, err
	}
	rows, err := q.WeekOutcomes(ctx, ratingdb.WeekOutcomesParams{Week: date(sp.week), GroupIds: ids})
	if err != nil {
		return AdminWeek{}, err
	}
	settled := map[int32][]ratingdb.WeekOutcomesRow{}
	teacherIDs := map[int32]bool{}
	for _, r := range rows {
		settled[r.GroupID] = append(settled[r.GroupID], r)
		for _, t := range r.TeacherIds {
			teacherIDs[t] = true
		}
	}
	if err := toldOff(ctx, q, sp, groups); err != nil {
		return AdminWeek{}, err
	}
	if err := s.missingUnderMarks(ctx, q, sp, now, ids, groups, &out); err != nil {
		return AdminWeek{}, err
	}
	for _, g := range groups {
		for _, t := range g.teachers {
			teacherIDs[t] = true
		}
	}
	list := make([]int32, 0, len(teacherIDs))
	for id := range teacherIDs {
		list = append(list, id)
	}
	found, err := q.TeacherNames(ctx, list)
	if err != nil {
		return AdminWeek{}, err
	}
	names := map[int32]string{}
	for _, t := range found {
		names[t.ID] = fullName(t.FirstName, t.LastName)
	}
	totals := map[int32]*AdminWeekTeacher{}
	total := func(id int32) *AdminWeekTeacher {
		if totals[id] == nil {
			totals[id] = &AdminWeekTeacher{ID: id, Name: names[id]}
		}
		return totals[id]
	}
	for _, g := range groups {
		ended := settled[g.ID]
		if len(g.lessons) == 0 && len(ended) == 0 {
			continue
		}
		v := AdminWeekGroup{ID: g.ID, Name: g.Name, Office: g.Office, Required: g.Required, State: g.state(sp, today, now), Settled: g.Settled, NotCounted: g.notCounted(), NoFines: g.noFines,
			Lessons: dates(g.lessons), Teachers: []string{}, MissingStudents: []MissingStudent{}}
		if today.Before(sp.week) && g.skip == SkipDays {
			v.NotCounted = nil
		}
		if out.NotCounted != nil {
			v.NotCounted = &out.NotCounted.Reason
		}
		rated, due, missing := g.counts()
		teachers := whoPays(g.taught)
		if v.Settled {
			v.State = WeekClosed
			due, missing = 0, 0
			var shared []int32
			for _, r := range ended {
				for _, t := range r.TeacherIds {
					if !slices.Contains(shared, t) {
						shared = append(shared, t)
					}
				}
				if r.NotCounted.Valid {
					v.NotCounted = &r.NotCounted.String
				}
				if r.Outcome.String == outcomeExcused {
					continue
				}
				due++
				if r.Outcome.String == outcomeMissed {
					missing++
				}
			}
			if len(shared) > 0 {
				teachers = shared
			}
		}
		if v.NotCounted != nil { // no figures of a week that isn't counted
			due, missing, ended = 0, 0, nil
		}
		v.WeekCounts = WeekCounts{len(g.students), rated, due, missing}
		if v.Settled {
			for _, r := range ended {
				if r.Outcome.String != outcomeMissed {
					continue
				}
				m := MissingStudent{ClientID: r.StudentClientID, Name: fullName(r.LastName, r.FirstName)}
				if r.PenaltyID.Valid {
					m.Fine = &WeekedFine{ID: r.PenaltyID.Int64, AmountUZS: int(r.AmountUzs.Int32), Status: r.Status.String}
					out.Fines++
					if r.Status.String == "open" {
						out.OpenUZS += int64(r.AmountUzs.Int32)
						for _, t := range r.TeacherIds {
							total(t).OpenUZS += int64(r.AmountUzs.Int32) / int64(len(r.TeacherIds))
						}
					}
				}
				v.MissingStudents = append(v.MissingStudents, m)
			}
		} else {
			for _, st := range g.students {
				if v.NotCounted == nil && st.due && !st.rated() {
					v.MissingStudents = append(v.MissingStudents, MissingStudent{ClientID: st.id, Name: fullName(st.last, st.first)})
				}
			}
		}
		sort.SliceStable(v.MissingStudents, func(i, j int) bool { return v.MissingStudents[i].Name < v.MissingStudents[j].Name })
		for _, t := range teachers {
			v.Teachers = append(v.Teachers, names[t])
			if v.NotCounted != nil {
				continue
			}
			x := total(t)
			x.Groups++
			x.Due += due
			x.Missing += missing
			x.Rated += due - missing
		}
		sort.Strings(v.Teachers)
		out.Students += v.Students
		out.Rated += rated
		out.Due += due
		out.Missing += missing
		out.Groups = append(out.Groups, v)
	}
	for _, t := range totals {
		out.Teachers = append(out.Teachers, *t)
	}
	// Who has the most to do first.
	sort.Slice(out.Teachers, func(i, j int) bool {
		a, b := out.Teachers[i], out.Teachers[j]
		if a.Missing != b.Missing {
			return a.Missing > b.Missing
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.ID < b.ID
	})
	return out, nil
}

// adminWeekSkip fills in whether the week is counted, and the office's marks
// (an admin of some branches sees the school's and theirs).
func (s *Service) adminWeekSkip(ctx context.Context, q *ratingdb.Queries, sc scope.Offices, sp span, now time.Time, out *AdminWeek) error {
	w, err := q.GetWeek(ctx, date(sp.week))
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	offs, err := q.WeeksOff(ctx, date(sp.week))
	if err != nil {
		return err
	}
	for _, o := range offs {
		w := WeekOff{Office: o.Office, Reason: o.Reason, By: o.CreatedBy, CanTakeBack: canTakeBack(w, sp, now)}
		if o.OfficeID.Valid {
			if !sc.Has(o.OfficeID.Int32) {
				continue
			}
			w.OfficeID = &o.OfficeID.Int32
		}
		out.Off = append(out.Off, w)
	}
	log, err := q.WeekOffLog(ctx, date(sp.week))
	if err != nil {
		return err
	}
	marks, err := offMarks(ctx, q, log, sp, sc)
	if err != nil {
		return err
	}
	students := map[int]int{} // by the log's entry
	for _, m := range marks {
		for _, i := range m.entries {
			students[i] = len(m.students)
		}
	}
	for i, l := range log {
		c := WeekOffChange{Office: l.Office, Off: l.Off, Reason: l.Reason, By: l.ByName, At: l.At.Time.UTC(), Students: students[i]}
		if l.OfficeID.Valid {
			if !sc.Has(l.OfficeID.Int32) {
				continue
			}
			c.OfficeID = &l.OfficeID.Int32
		}
		out.OffLog = append(out.OffLog, c)
	}
	out.CanMarkOff = !w.DecidedAt.Valid
	if w.DecidedAt.Valid {
		out.NotCounted = notCounted(w.NotCounted, w.Note)
		return nil
	}
	why, note, err := officeSkip(ctx, q, sp.week)
	if err != nil {
		return err
	}
	switch {
	case why != "":
	case now.Before(sp.closesAt):
		// (The sync reads two weeks ahead: a later week is just not read yet.)
		known, err := s.daysRead(ctx, q, sp, false)
		if err != nil {
			return err
		}
		if !known && !s.today(now).Before(sp.week) {
			why = SkipDays
		}
	default:
		// Closed and not settled yet: what is known already.
		var late bool
		if why, note, late, err = s.schoolSkip(ctx, q, sp); err != nil {
			return err
		}
		if late {
			why = ""
			if !now.Before(sp.acceptsTill) {
				until := sp.acceptsTill.Add(WaitForDays).UTC()
				out.WaitingUntil = &until
			}
		}
	}
	out.NotCounted = notCounted(pgtype.Text{String: why, Valid: why != ""}, note)
	return nil
}

// missingUnderMarks counts, for each of the office's marks, the ratings that
// count again when it is taken back: due but for the mark and not given; once
// the week has closed, only those kept as due then.
func (s *Service) missingUnderMarks(ctx context.Context, q *ratingdb.Queries, sp span, now time.Time, ids []int32, groups []*weekGroup, out *AdminWeek) error {
	if len(out.Off) == 0 {
		return nil
	}
	rows, err := q.KeptWeekRows(ctx, ratingdb.KeptWeekRowsParams{Week: date(sp.week), GroupIds: ids})
	if err != nil {
		return err
	}
	if !now.Before(sp.closesAt) {
		why, late, err := s.factSkip(ctx, q, sp)
		if err != nil {
			return err
		}
		if why != "" && !late {
			for i := range out.Off {
				out.Off[i].Otherwise = &why
			}
			return nil
		}
	}
	log, err := q.WeekOffLog(ctx, date(sp.week))
	if err != nil {
		return err
	}
	// fined: a rating missing in the group would be, were every mark taken back now.
	fined := func(g *weekGroup) bool {
		return !stoodInTheEnd(log, pgtype.Int4{}, sp, now) && (!g.OfficeID.Valid || !stoodInTheEnd(log, g.OfficeID, sp, now))
	}
	for i, o := range out.Off {
		var of pgtype.Int4
		if o.OfficeID != nil {
			of = pgtype.Int4{Int32: *o.OfficeID, Valid: true}
		}
		out.Off[i].NoFines = stoodInTheEnd(log, of, sp, now) || (of.Valid && stoodInTheEnd(log, pgtype.Int4{}, sp, now))
	}
	kept := map[groupStudent]bool{}
	for _, r := range rows {
		kept[groupStudent{r.GroupID, r.StudentClientID}] = true
	}
	for _, g := range groups {
		var only *WeekOff // the one mark that covers the group
		n := 0
		for i, o := range out.Off {
			if o.OfficeID == nil || (g.OfficeID.Valid && *o.OfficeID == g.OfficeID.Int32) {
				only = &out.Off[i]
				n++
			}
		}
		if n != 1 {
			continue
		}
		for _, st := range g.students {
			if st.owed && !st.rated() && (now.Before(sp.closesAt) || kept[groupStudent{g.ID, st.id}]) {
				only.Missing++
				if fined(g) {
					only.Fined++
				}
			}
		}
	}
	return nil
}

// settingsView is the rules with what the panel needs to change the Monday.
type settingsView struct {
	Settings
	// WeeklyStarted: the Monday has come; it can't be changed any more.
	WeeklyStarted bool `json:"weekly_started"`
	// NextMonday is the first one that can be chosen.
	NextMonday string `json:"next_monday"`
}

func (h *Handler) settingsView(c Settings) settingsView {
	today := h.today()
	return settingsView{Settings: c, WeeklyStarted: c.weekly(today), NextMonday: monday(today).AddDate(0, 0, 7).Format(dayLayout)}
}

func (h *Handler) adminSaveWeekly(w http.ResponseWriter, r *http.Request) {
	var in struct {
		From *string `json:"from"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	var from *time.Time
	if in.From != nil {
		d, ok := h.dayOf(w, r, *in.From)
		if !ok {
			return
		}
		from = &d
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.SaveWeeklyFrom(r.Context(), p.Name, from, h.now())
	if err != nil {
		h.fail(w, r, "save weekly ratings", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, h.settingsView(out))
}

// adminWeekOff marks a week as off, or takes the mark back: for one of the
// admin's branches, or (office_id null) the whole school.
func (h *Handler) adminWeekOff(w http.ResponseWriter, r *http.Request) {
	day, ok := h.dayOf(w, r, r.PathValue("week"))
	if !ok {
		return
	}
	var in struct {
		OfficeID *int32 `json:"office_id"`
		Off      *bool  `json:"off"`
		Reason   string `json:"reason"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if in.Off == nil {
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalidRating, "off is true or false")
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	change := h.svc.MarkWeekOff
	if !*in.Off {
		change = h.svc.UnmarkWeekOff
	}
	err := change(r.Context(), p.Scope(), p.Name, day, h.now(), in.OfficeID, in.Reason)
	switch {
	case errors.Is(err, ErrClosed) && *in.Off:
		httpx.WriteError(w, r, http.StatusConflict, CodeRatingClosed, "this week is settled already: waive its fines instead")
	case errors.Is(err, ErrClosed):
		httpx.WriteError(w, r, http.StatusConflict, CodeRatingClosed, "it is too late to take this back, or the week is being settled at this moment")
	case err != nil:
		h.fail(w, r, "mark a week off", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handler) adminWeeks(w http.ResponseWriter, r *http.Request) {
	day, ok := h.weekQuery(w, r)
	if !ok {
		return
	}
	out, err := h.svc.AdminWeek(r.Context(), adminScope(r), day, h.now())
	if err != nil {
		h.fail(w, r, "rating weeks", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

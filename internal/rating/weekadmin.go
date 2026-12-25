package rating

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/admin"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/platform/postgres"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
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
}

// MarkWeekOff marks the week day is in as off, for a branch or (office nil)
// the whole school: nothing is due in it. For a week to come, this one, or
// the one just past until it is settled (ErrClosed after).
func (s *Service) MarkWeekOff(ctx context.Context, sc scope.Offices, by string, day, now time.Time, office *int32, reason string) error {
	reason = cleanText(reason)
	if utf8.RuneCountInString(reason) > 220 {
		return &InputError{"a reason is at most 220 characters"}
	}
	return s.changeWeekOff(ctx, sc, day, now, office, func(q *ratingdb.Queries, week pgtype.Date, of pgtype.Int4) error {
		return q.MarkWeekOff(ctx, ratingdb.MarkWeekOffParams{Week: week, OfficeID: of, Reason: reason, CreatedBy: by})
	})
}

// UnmarkWeekOff takes the mark back. What is due comes back only while the
// week is open. ErrNotFound if there was none.
func (s *Service) UnmarkWeekOff(ctx context.Context, sc scope.Offices, day, now time.Time, office *int32) error {
	return s.changeWeekOff(ctx, sc, day, now, office, func(q *ratingdb.Queries, week pgtype.Date, of pgtype.Int4) error {
		n, err := q.UnmarkWeekOff(ctx, ratingdb.UnmarkWeekOffParams{Week: week, OfficeID: of})
		if err == nil && n == 0 {
			return ErrNotFound
		}
		return err
	})
}

func (s *Service) changeWeekOff(ctx context.Context, sc scope.Offices, day, now time.Time, office *int32, change func(*ratingdb.Queries, pgtype.Date, pgtype.Int4) error) error {
	if office == nil && !sc.All || office != nil && !sc.Has(*office) {
		return ErrNotFound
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
		if err := q.LockWeek(ctx, ratingdb.LockWeekParams{Week: date(sp.week)}); err != nil {
			return err
		}
		w, err := q.GetWeek(ctx, date(sp.week))
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if w.DecidedAt.Valid || !now.Before(sp.acceptsTill) {
			return ErrClosed
		}
		return change(q, date(sp.week), of)
	})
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
	// Off are the marks of the week as off; CanMarkOff: it isn't settled yet.
	Off        []WeekOff `json:"off"`
	CanMarkOff bool      `json:"can_mark_off"`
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
		SettlesAt: sp.acceptsTill.UTC(), Off: []WeekOff{}, Groups: []AdminWeekGroup{}, Teachers: []AdminWeekTeacher{}}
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
		v := AdminWeekGroup{ID: g.ID, Name: g.Name, Office: g.Office, Required: g.Required, State: g.state(sp, today, now), Settled: g.Settled, NotCounted: g.notCounted(),
			Lessons: dates(g.lessons), Teachers: []string{}, MissingStudents: []MissingStudent{}}
		if today.Before(sp.week) && g.skip == SkipDays {
			v.NotCounted = nil
		}
		if out.NotCounted != nil {
			v.NotCounted = &out.NotCounted.Reason
		}
		rated, due, missing := g.counts()
		teachers := g.teachers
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
	offs, err := q.WeeksOff(ctx, date(sp.week))
	if err != nil {
		return err
	}
	for _, o := range offs {
		w := WeekOff{Office: o.Office, Reason: o.Reason, By: o.CreatedBy}
		if o.OfficeID.Valid {
			if !sc.Has(o.OfficeID.Int32) {
				continue
			}
			w.OfficeID = &o.OfficeID.Int32
		}
		out.Off = append(out.Off, w)
	}
	w, err := q.GetWeek(ctx, date(sp.week))
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	out.CanMarkOff = !w.DecidedAt.Valid && now.Before(sp.acceptsTill)
	if w.DecidedAt.Valid {
		out.NotCounted = notCounted(w.NotCounted, w.Note)
		return nil
	}
	why, note, err := s.schoolSkip(ctx, q, sp, false)
	if err != nil {
		return err
	}
	if why == SkipDays && s.today(now).Before(sp.week) {
		why = "" // the sync reads two weeks ahead: a later one is just not read yet
	}
	// Closed and not settled yet: what is known already.
	if why == "" && !now.Before(sp.closesAt) && (!w.LastRun.Valid || w.LastRun.Time.Before(sp.closesAt.Add(-LastNotice))) {
		why = SkipWorker
	}
	out.NotCounted = notCounted(pgtype.Text{String: why, Valid: why != ""}, note)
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

// adminWeekOff marks a week as off, adminWeekOn takes the mark back: for one
// of the admin's branches, or (office_id null) the whole school.
func (h *Handler) adminWeekOff(w http.ResponseWriter, r *http.Request) {
	day, ok := h.dayOf(w, r, r.PathValue("week"))
	if !ok {
		return
	}
	var in struct {
		OfficeID *int32 `json:"office_id"`
		Reason   string `json:"reason"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	if err := h.svc.MarkWeekOff(r.Context(), p.Scope(), p.Name, day, h.now(), in.OfficeID, in.Reason); err != nil {
		h.failOff(w, r, "mark a week off", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) failOff(w http.ResponseWriter, r *http.Request, what string, err error) {
	if errors.Is(err, ErrClosed) {
		httpx.WriteError(w, r, http.StatusConflict, CodeRatingClosed, "this week is settled already: waive its fines instead")
		return
	}
	h.fail(w, r, what, err)
}

func (h *Handler) adminWeekOn(w http.ResponseWriter, r *http.Request) {
	day, ok := h.dayOf(w, r, r.PathValue("week"))
	if !ok {
		return
	}
	var office *int32
	if v := r.URL.Query().Get("office_id"); v != "" {
		id, err := strconv.ParseInt(v, 10, 32)
		if err != nil {
			httpx.NotFound(w, r)
			return
		}
		n := int32(id)
		office = &n
	}
	p, _ := admin.PrincipalFrom(r.Context())
	if err := h.svc.UnmarkWeekOff(r.Context(), p.Scope(), day, h.now(), office); err != nil {
		h.failOff(w, r, "take a week off back", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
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

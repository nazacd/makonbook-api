package rating

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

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

// AdminWeek is GET /v1/admin/rating/weeks: a week in the admin's branches.
type AdminWeek struct {
	On         bool    `json:"on"` // rated as a whole; off: by lesson
	WeeklyFrom *string `json:"weekly_from"`
	WeekLimits
	ThisWeek string `json:"this_week"`
	State    string `json:"state"`
	// SettlesAt is when the missed ratings become fines.
	SettlesAt time.Time `json:"settles_at"`
	WeekCounts
	Fines    int                `json:"fines"`
	OpenUZS  int64              `json:"open_uzs"` // not waived
	Groups   []AdminWeekGroup   `json:"groups"`
	Teachers []AdminWeekTeacher `json:"teachers"`
}

// AdminWeekGroup is a group with a lesson that week.
type AdminWeekGroup struct {
	ID       int32    `json:"id"`
	Name     string   `json:"name"`
	Office   string   `json:"office"`
	Required bool     `json:"required"`
	State    string   `json:"state"`
	Settled  bool     `json:"settled"`
	Lessons  []string `json:"lessons"`
	Teachers []string `json:"teachers"`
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
		SettlesAt: sp.acceptsTill.UTC(), Groups: []AdminWeekGroup{}, Teachers: []AdminWeekTeacher{}}
	if !out.On {
		return out, nil
	}
	q := ratingdb.New(s.pool)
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
		v := AdminWeekGroup{ID: g.ID, Name: g.Name, Office: g.Office, Required: g.Required, State: g.state(sp, today, now), Settled: len(ended) > 0,
			Lessons: dates(g.lessons), Teachers: []string{}, MissingStudents: []MissingStudent{}}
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
				if r.Outcome.String == outcomeExcused {
					continue
				}
				due++
				if r.Outcome.String == outcomeMissed {
					missing++
				}
			}
			teachers = shared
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
				if st.due && !st.rated() {
					v.MissingStudents = append(v.MissingStudents, MissingStudent{ClientID: st.id, Name: fullName(st.last, st.first)})
				}
			}
		}
		sort.SliceStable(v.MissingStudents, func(i, j int) bool { return v.MissingStudents[i].Name < v.MissingStudents[j].Name })
		for _, t := range teachers {
			v.Teachers = append(v.Teachers, names[t])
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

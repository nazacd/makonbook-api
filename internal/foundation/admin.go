package foundation

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/admin"
	"github.com/nazacd/makonbook-api/internal/foundation/foundationdb"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
)

// Delays for managers (spec 42.6): every group of a live course in the
// admin's branches, where its flow is, its extra stops, and when it should
// end and is now expected to.
//
//   - The course start is the first place started (or the seed's estimate).
//   - The planned end: the course's lessons laid one a lesson day (spec 29.7)
//     from the start, the start counting as the first when it is one: the
//     day of the last.
//   - The expected end: the places ahead (extra stops too) laid one a
//     lesson day from today (from the next lesson day when the group
//     finished a place today and has not started the next); the day of the
//     last done once everything is.
//   - The delay is the extra stops, in lessons; late_days the expected end
//     less the planned one.
//   - Past the end of a group's schedule the days go on on its last slots'
//     weekdays (beyond_schedule), so a late group always has its ends.

// DelayGroup is a group on the managers' delays page.
type DelayGroup struct {
	Group       GroupHead    `json:"group"`
	Office      *OfficeRef   `json:"office"`
	Course      CourseRef    `json:"course"`
	Teachers    []TeacherRef `json:"teachers"`
	Current     *PlaceRef    `json:"current"` // the place learning, else the next to start; null once all are done
	Lessons     int          `json:"lessons"`
	LessonsDone int          `json:"lessons_done"`
	Places      int          `json:"places"` // lessons and extra stops
	PlacesDone  int          `json:"places_done"`
	ExtraStops  int          `json:"extra_stops"`
	// LessonsOutside: of the lessons done, those taught outside the app (the
	// group's lesson was set past them), never counted as taught in the app.
	LessonsOutside int     `json:"lessons_outside"`
	Jumps          int     `json:"jumps"`        // changes of the group's lesson after its setup
	OpenReviews    int     `json:"open_reviews"` // large jumps a manager has not reviewed
	DelayLessons   int     `json:"delay_lessons"`
	StartedOn      *string `json:"started_on"`
	PlannedEnd     *string `json:"planned_end"`
	ExpectedEnd    *string `json:"expected_end"`
	LateDays       *int    `json:"late_days"`
	// BeyondSchedule: an end was laid past the end of the group's schedule,
	// on its last weekdays (the office has not entered the next one yet).
	BeyondSchedule bool `json:"beyond_schedule"`
	Seeded         bool `json:"seeded"` // its flow began from the old count (41.10)
}

// OfficeRef names a branch.
type OfficeRef struct {
	ID   int32  `json:"id"`
	Name string `json:"name"`
}

// CourseRef names a course.
type CourseRef struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// PlaceRef names a place of a flow and its state.
type PlaceRef struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
	State string `json:"state"`
}

// DelayDetail is a group's page: its row, its flow with the log, and its
// extra stops (removed ones too).
type DelayDetail struct {
	DelayGroup
	Flow          *FlowView       `json:"flow"`
	ExtraStopList []ExtraStopView `json:"extra_stop_list"` // removed ones too, oldest first
	JumpList      []Jump          `json:"jump_list"`       // every set of its lesson (the setup too), newest first
}

func day(t time.Time) *string {
	s := t.Format(time.DateOnly)
	return &s
}

// delayOf lays a group's flow on its lesson days.
func (s *Service) delayOf(lc *liveCourse, g foundationdb.CourseGroupsRow, f *flow, cal *calendar, names map[int32]string) DelayGroup {
	d := DelayGroup{Group: GroupHead{ID: g.ID, Name: g.Name}, Course: CourseRef{ID: lc.id, Title: lc.route.Course.Title},
		Teachers: []TeacherRef{}, Lessons: len(lc.route.Lessons), Places: len(f.places), Seeded: f.row.SeededLesson.Valid}
	if g.OfficeID.Valid {
		d.Office = &OfficeRef{ID: g.OfficeID.Int32, Name: g.Office}
	}
	for _, id := range g.TeacherIds {
		d.Teachers = append(d.Teachers, TeacherRef{ID: id, Name: names[id]})
	}
	for _, p := range f.places {
		if p.State == FlowDone {
			d.PlacesDone++
			if p.Kind == PlaceLesson {
				d.LessonsDone++
				if p.Done.Outside {
					d.LessonsOutside++
				}
			}
		}
	}
	for _, a := range f.actions {
		if _, gone := f.undone[a.ID]; a.Action != ActionSet || gone {
			continue
		}
		if !a.Setup {
			d.Jumps++
		}
		if a.NeedsReview && !a.ReviewedAt.Valid {
			d.OpenReviews++
		}
	}
	d.ExtraStops = d.Places - d.Lessons
	d.DelayLessons = d.ExtraStops
	i := f.current()
	if i < 0 {
		i = f.next()
	}
	if i < len(f.places) {
		p := f.places[i]
		d.Current = &PlaceRef{ID: p.ID, Kind: p.Kind, Title: p.Title, State: p.State}
	}
	e := s.endsOf(f, cal, d.Lessons)
	d.StartedOn, d.PlannedEnd, d.ExpectedEnd, d.LateDays, d.BeyondSchedule = e.Start, e.Planned, e.Expected, e.Late, e.Beyond
	return d
}

// ends are a flow's course start, planned and expected end, and how late.
type ends struct {
	Start, Planned, Expected *string
	Late                     *int
	Beyond                   bool
}

// endsOf lays a flow on its group's lesson days (see the top of the file).
func (s *Service) endsOf(f *flow, cal *calendar, lessons int) ends {
	var e ends
	start, ok := f.startedOn(s.loc)
	if !ok {
		return e
	}
	e.Start = day(start)
	var planned time.Time
	if end, beyond, ok := cal.next(start, lessons); ok && lessons > 0 {
		planned, e.Planned, e.Beyond = end, day(end), beyond
	}
	var lastDone time.Time
	for _, p := range f.places {
		if p.State == FlowDone && p.Done.At.After(lastDone) {
			lastDone = p.Done.At
		}
	}
	today := s.today()
	var expected time.Time
	switch left := f.left(); left {
	case 0:
		expected, ok = s.dayOf(lastDone), !lastDone.IsZero()
	default:
		from := today
		if f.current() < 0 && !lastDone.IsZero() && s.dayOf(lastDone).Equal(today) {
			from = today.AddDate(0, 0, 1)
		}
		var beyond bool
		expected, beyond, ok = cal.next(from, left)
		e.Beyond = e.Beyond || beyond
	}
	if ok {
		e.Expected = day(expected)
		if e.Planned != nil {
			late := int(expected.Sub(planned).Hours() / 24)
			e.Late = &late
		}
	}
	return e
}

// Delays lists the groups of live courses (one course, when given) in the
// admin's branches (one branch, when given), by branch and name.
func (s *Service) Delays(ctx context.Context, sc scope.Offices, course string, office *int32) ([]DelayGroup, error) {
	out, _, err := s.delays(ctx, sc, course, office, nil)
	return out, err
}

// delays is Delays, also giving the flows (only of the group only, when
// given).
func (s *Service) delays(ctx context.Context, sc scope.Offices, course string, office, only *int32) ([]DelayGroup, map[int32]*flow, error) {
	q := foundationdb.New(s.pool)
	live, err := s.LiveCourses(ctx)
	if err != nil {
		return nil, nil, err
	}
	rows, err := q.CourseGroups(ctx, foundationdb.CourseGroupsParams{Today: date(s.today()), AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return nil, nil, err
	}
	byCourse := map[string][]foundationdb.CourseGroupsRow{}
	var ids, teachers []int32
	for _, r := range rows {
		c, ok := GroupCourse(r.Discipline, r.Level)
		switch {
		case !ok, course != "" && c.ID != course, office != nil && (!r.OfficeID.Valid || r.OfficeID.Int32 != *office),
			only != nil && r.ID != *only:
			continue
		}
		byCourse[c.ID] = append(byCourse[c.ID], r)
		ids = append(ids, r.ID)
		teachers = append(teachers, r.TeacherIds...)
	}
	cals, err := calendars(ctx, q, ids)
	if err != nil {
		return nil, nil, err
	}
	names, err := teacherNames(ctx, q, teachers)
	if err != nil {
		return nil, nil, err
	}
	out := []DelayGroup{}
	flows := map[int32]*flow{}
	for _, c := range live {
		groups := byCourse[c.ID]
		if len(groups) == 0 {
			continue
		}
		lc, err := s.live(ctx, c.ID)
		if err != nil {
			return nil, nil, err
		}
		infos := make([]foundationdb.GroupInfoRow, len(groups))
		for i, g := range groups {
			infos[i] = foundationdb.GroupInfoRow{ID: g.ID, Name: g.Name, Discipline: g.Discipline, Level: g.Level, StartsOn: g.StartsOn}
		}
		fl, flowNames, err := s.groupFlows(ctx, lc, infos)
		if err != nil {
			return nil, nil, err
		}
		for id, n := range flowNames {
			names[id] = n
		}
		for _, g := range groups {
			flows[g.ID] = fl[g.ID]
			out = append(out, s.delayOf(lc, g, fl[g.ID], cals[g.ID], names))
		}
	}
	return out, flows, nil
}

// Delay is one group's page.
func (s *Service) Delay(ctx context.Context, sc scope.Offices, groupID int32) (*DelayDetail, error) {
	rows, flows, err := s.delays(ctx, sc, "", nil, &groupID)
	if err != nil {
		return nil, err
	}
	if len(rows) != 1 {
		return nil, ErrNotFound
	}
	d := &DelayDetail{DelayGroup: rows[0], ExtraStopList: []ExtraStopView{}}
	lc, err := s.live(ctx, d.Course.ID)
	if err != nil {
		return nil, err
	}
	f := flows[groupID]
	q := foundationdb.New(s.pool)
	names, err := teacherNames(ctx, q, flowTeachers(f.actions, mapValues(f.stops)))
	if err != nil {
		return nil, err
	}
	d.Flow = f.view(lc, d.Group, names, s.loc)
	d.JumpList = flowJumps(lc, f, d.Group, d.Office, names)
	for _, x := range f.stops {
		d.ExtraStopList = append(d.ExtraStopList, stopView(lc, f, d.Group, x, names))
	}
	sortStops(d.ExtraStopList)
	return d, nil
}

func mapValues[K comparable, V any](m map[K]V) []V {
	out := make([]V, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

func sortStops(v []ExtraStopView) {
	slices.SortStableFunc(v, func(a, b ExtraStopView) int { return a.CreatedAt.Compare(b.CreatedAt) })
}

// AdminCourse is a live course for the panel's filter.
type AdminCourse struct {
	ID      string `json:"id"`
	Subject string `json:"subject"`
	Level   string `json:"level"`
	Title   string `json:"title"`
	Version int32  `json:"version"`
	Lessons int    `json:"lessons"`
}

// AdminCourses lists the live courses.
func (s *Service) AdminCourses(ctx context.Context) ([]AdminCourse, error) {
	live, err := s.LiveCourses(ctx)
	if err != nil {
		return nil, err
	}
	out := []AdminCourse{}
	for _, c := range live {
		lc, err := s.live(ctx, c.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, AdminCourse{ID: c.ID, Subject: c.Subject, Level: c.Level, Title: lc.route.Course.Title, Version: lc.version,
			Lessons: len(lc.route.Lessons)})
	}
	return out, nil
}

// RegisterAdmin adds the admin panel's routes: need guards the delays (the
// courses right: an admin sees their branches' groups only), reviews the
// large lesson changes' review and undo (the course_reviews right: managers
// and methodists, the CEO and the IT moderator).
func (h *Handler) RegisterAdmin(mux *http.ServeMux, need, reviews func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /v1/admin/courses", need(h.adminCourses))
	mux.HandleFunc("GET /v1/admin/courses/groups", need(h.adminDelays))
	mux.HandleFunc("GET /v1/admin/courses/groups/{id}", need(h.adminDelay))
	mux.HandleFunc("GET /v1/admin/courses/reviews", reviews(h.adminJumps))
	mux.HandleFunc("POST /v1/admin/courses/reviews/{id}/review", reviews(h.adminReviewJump))
	mux.HandleFunc("POST /v1/admin/courses/reviews/{id}/undo", reviews(h.adminUndoJump))
}

func (h *Handler) adminJumps(w http.ResponseWriter, r *http.Request) {
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.Jumps(r.Context(), p.Scope(), r.URL.Query().Get("all") == "true")
	if err != nil {
		h.fail(w, r, "admin jumps", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"jumps": out})
}

func jumpID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "not found")
		return 0, false
	}
	return id, true
}

func (h *Handler) adminReviewJump(w http.ResponseWriter, r *http.Request) {
	p, _ := admin.PrincipalFrom(r.Context())
	id, ok := jumpID(w, r)
	if !ok {
		return
	}
	if err := h.svc.ReviewJump(r.Context(), p.Scope(), id, p.Name); err != nil {
		h.fail(w, r, "review jump", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) adminUndoJump(w http.ResponseWriter, r *http.Request) {
	p, _ := admin.PrincipalFrom(r.Context())
	id, ok := jumpID(w, r)
	if !ok {
		return
	}
	if err := h.svc.UndoJump(r.Context(), p.Scope(), id, p.Name); err != nil {
		h.fail(w, r, "undo jump", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) adminCourses(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.AdminCourses(r.Context())
	if err != nil {
		h.fail(w, r, "admin courses", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"courses": out})
}

func (h *Handler) adminDelays(w http.ResponseWriter, r *http.Request) {
	p, _ := admin.PrincipalFrom(r.Context())
	var office *int32
	if v := r.URL.Query().Get("office_id"); v != "" {
		n, err := strconv.ParseInt(v, 10, 32)
		if err != nil {
			httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "office_id is a number")
			return
		}
		id := int32(n)
		office = &id
	}
	course := r.URL.Query().Get("course")
	if _, ok := CourseByID(course); course != "" && !ok {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "no such course")
		return
	}
	out, err := h.svc.Delays(r.Context(), p.Scope(), course, office)
	if err != nil {
		h.fail(w, r, "admin delays", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"date": h.svc.today().Format(time.DateOnly), "groups": out})
}

func (h *Handler) adminDelay(w http.ResponseWriter, r *http.Request) {
	p, _ := admin.PrincipalFrom(r.Context())
	id, ok := groupID(w, r)
	if !ok {
		return
	}
	out, err := h.svc.Delay(r.Context(), p.Scope(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		h.fail(w, r, "admin delay", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

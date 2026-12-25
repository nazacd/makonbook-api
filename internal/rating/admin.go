package rating

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/admin"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
	"github.com/nazacd/makonbook-api/internal/rating/ratingdb"
)

// The rating for the admins (spec 29.6 on): the rules, which groups must be
// rated and on which days, what was missed and the fines, who is kept off the
// board; and the term grades (30). Everything is of the admin's branches.

var weekdayNames = [7]string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

// AdminGroup is a group with lessons, for the Lesson calendars page.
type AdminGroup struct {
	ID        int32  `json:"id"`
	Name      string `json:"name"`
	Office    string `json:"office"`
	Required  bool   `json:"required"`
	UpdatedBy string `json:"updated_by"`
	// The weekdays of its schedule now, and who teaches.
	Weekdays []string `json:"weekdays"`
	Teachers []string `json:"teachers"`
	// This week's lessons after the changes, and which of them must be rated.
	Week []GroupDay `json:"week"`
	// Changes to its lesson days from a week ago on.
	Exceptions []Exception `json:"exceptions"`
}

type GroupDay struct {
	Date      string `json:"date"`
	Mandatory bool   `json:"mandatory"`
}

// Exception is a change to a group's lesson days.
type Exception struct {
	Date      string `json:"date"`
	Action    string `json:"action"` // cancelled | added
	Reason    string `json:"reason"`
	CreatedBy string `json:"created_by"`
}

// AdminGroups lists the groups of the admin's branches that have lessons.
func (s *Service) AdminGroups(ctx context.Context, sc scope.Offices, today time.Time) ([]AdminGroup, error) {
	cfg, err := s.settings(ctx)
	if err != nil {
		return nil, err
	}
	q := ratingdb.New(s.pool)
	groups, err := q.AdminGroups(ctx, ratingdb.AdminGroupsParams{AllOffices: sc.All, OfficeIds: sc.List(), Today: date(today)})
	if err != nil {
		return nil, err
	}
	slots, err := q.AdminSlots(ctx, ratingdb.AdminSlotsParams{AllOffices: sc.All, OfficeIds: sc.List(), Today: date(today)})
	if err != nil {
		return nil, err
	}
	changes, err := q.AdminExceptions(ctx, ratingdb.AdminExceptionsParams{AllOffices: sc.All, OfficeIds: sc.List(), Since: date(today.AddDate(0, 0, -7))})
	if err != nil {
		return nil, err
	}
	cals := map[int32]*calendar{}
	teacherIDs := map[int32]bool{}
	for _, sl := range slots {
		c := cals[sl.GroupID]
		if c == nil {
			c = &calendar{changes: map[string]string{}}
			cals[sl.GroupID] = c
		}
		c.slots = append(c.slots, ratingdb.SlotsRow{BeginDate: sl.BeginDate, EndDate: sl.EndDate, Weekdays: sl.Weekdays, TeacherIds: sl.TeacherIds})
		for _, id := range sl.TeacherIds {
			teacherIDs[id] = true
		}
	}
	byGroup := map[int32][]Exception{}
	for _, e := range changes {
		day := e.Date.Time.Format(dayLayout)
		byGroup[e.GroupID] = append(byGroup[e.GroupID], Exception{Date: day, Action: e.Action, Reason: e.Reason, CreatedBy: e.CreatedBy})
		if c := cals[e.GroupID]; c != nil {
			c.changes[day] = e.Action
		}
	}
	ids := make([]int32, 0, len(teacherIDs))
	for id := range teacherIDs {
		ids = append(ids, id)
	}
	names := map[int32]string{}
	teachers, err := q.TeacherNames(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, t := range teachers {
		names[t.ID] = strings.TrimSpace(t.FirstName + " " + t.LastName)
	}
	week := monday(today)
	out := make([]AdminGroup, 0, len(groups))
	for _, g := range groups {
		ag := AdminGroup{ID: g.ID, Name: g.Name, Office: g.Office, Required: g.Required, UpdatedBy: g.UpdatedBy, Weekdays: []string{}, Teachers: []string{}, Week: []GroupDay{}, Exceptions: byGroup[g.ID]}
		if ag.Exceptions == nil {
			ag.Exceptions = []Exception{}
		}
		c := cals[g.ID]
		if c == nil {
			out = append(out, ag)
			continue
		}
		var bits int16
		seen := map[int32]bool{}
		for _, sl := range c.slots {
			if sl.BeginDate.Valid && sl.BeginDate.Time.After(today) {
				continue
			}
			bits |= sl.Weekdays
			for _, id := range sl.TeacherIds {
				if !seen[id] && names[id] != "" {
					seen[id] = true
					ag.Teachers = append(ag.Teachers, names[id])
				}
			}
		}
		sort.Strings(ag.Teachers)
		for i, n := range weekdayNames {
			if bits&(1<<i) != 0 {
				ag.Weekdays = append(ag.Weekdays, n)
			}
		}
		for d := week; d.Before(week.AddDate(0, 0, 7)); d = d.AddDate(0, 0, 1) {
			if c.lesson(d) {
				ag.Week = append(ag.Week, GroupDay{Date: d.Format(dayLayout), Mandatory: !cfg.weekly(d) && c.mandatory(d, cfg.RequiredPerWeek)})
			}
		}
		out = append(out, ag)
	}
	return out, nil
}

// SetRequired switches a group's lessons to "must be rated", or back.
func (s *Service) SetRequired(ctx context.Context, sc scope.Offices, by string, group int32, required bool) error {
	q := ratingdb.New(s.pool)
	if _, err := s.groupInScope(ctx, q, sc, group); err != nil {
		return err
	}
	return q.SetRequired(ctx, ratingdb.SetRequiredParams{GroupID: group, Required: required, UpdatedBy: by})
}

// SetException cancels a group's lesson on a day or adds one, from today on:
// what is past is settled by waiving its fines, not by changing the calendar.
func (s *Service) SetException(ctx context.Context, sc scope.Offices, by string, group int32, day, today time.Time, action, reason string) error {
	if action != "cancelled" && action != "added" {
		return &InputError{"the change is cancelled or added"}
	}
	reason = cleanText(reason)
	if utf8.RuneCountInString(reason) > 220 {
		return &InputError{"a reason is at most 220 characters"}
	}
	if day.Before(today) {
		return &InputError{"only today and later days can be changed; waive the fines of a past lesson instead"}
	}
	q := ratingdb.New(s.pool)
	if _, err := s.groupInScope(ctx, q, sc, group); err != nil {
		return err
	}
	return q.SetException(ctx, ratingdb.SetExceptionParams{GroupID: group, Date: date(day), Action: action, Reason: reason, CreatedBy: by})
}

// DeleteException takes a change back, from today on. ErrNotFound if there was none.
func (s *Service) DeleteException(ctx context.Context, sc scope.Offices, group int32, day, today time.Time) error {
	if day.Before(today) {
		return &InputError{"a past day's change stays as it was"}
	}
	q := ratingdb.New(s.pool)
	if _, err := s.groupInScope(ctx, q, sc, group); err != nil {
		return err
	}
	n, err := q.DeleteException(ctx, ratingdb.DeleteExceptionParams{GroupID: group, Date: date(day)})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// AdminReport is a month of what was due, given and missed, with the fines.
type AdminReport struct {
	Month     string         `json:"month"`
	FineUZS   int            `json:"fine_uzs"`
	Days      []ReportDay    `json:"days"` // of lessons
	Weeks     []ReportWeek   `json:"weeks"`
	Teachers  []TeacherTotal `json:"teachers"`
	Penalties []AdminPenalty `json:"penalties"`
	Totals    struct {
		Expected  int   `json:"expected"`
		Completed int   `json:"completed"`
		Missed    int   `json:"missed"`
		OpenUZS   int64 `json:"open_uzs"`
		WaivedUZS int64 `json:"waived_uzs"`
	} `json:"totals"`
}

type ReportDay struct {
	Date      string `json:"date"`
	Expected  int    `json:"expected"`
	Completed int    `json:"completed"`
	Missed    int    `json:"missed"`
}

// ReportWeek is a settled week (29.12), in the month of its Sunday.
type ReportWeek struct {
	Week  string `json:"week"`
	Until string `json:"until"`
	// NotCounted: why the week wasn't counted (the figures are 0 then); null: it was.
	NotCounted *NotCounted `json:"not_counted"`
	Expected   int         `json:"expected"`
	Completed  int         `json:"completed"`
	Missed     int         `json:"missed"`
}

// TeacherTotal: a teacher's fines of the month. A fine of a lesson (or a
// week) with several teachers is split between them.
type TeacherTotal struct {
	TeacherID int32  `json:"teacher_id"`
	Name      string `json:"name"`
	Fines     int    `json:"fines"`
	Open      int    `json:"open"`
	OpenUZS   int64  `json:"open_uzs"`
}

type AdminPenalty struct {
	ID   int64  `json:"id"`
	Date string `json:"date"`
	// Week (its Monday) and Until (Date): a weekly rating's. Null: a lesson's.
	Week        *string    `json:"week"`
	Until       *string    `json:"until"`
	GroupID     int32      `json:"group_id"`
	GroupName   string     `json:"group_name"`
	Office      string     `json:"office"`
	StudentName string     `json:"student_name"`
	Teachers    []string   `json:"teachers"`
	AmountUZS   int        `json:"amount_uzs"`
	Status      string     `json:"status"` // open | waived
	ReviewedBy  *string    `json:"reviewed_by"`
	ReviewedAt  *time.Time `json:"reviewed_at"`
	Note        string     `json:"note"`
}

// AdminReport reads a month for the admin's branches.
func (s *Service) AdminReport(ctx context.Context, sc scope.Offices, month time.Time) (AdminReport, error) {
	cfg, err := s.settings(ctx)
	if err != nil {
		return AdminReport{}, err
	}
	q := ratingdb.New(s.pool)
	out := AdminReport{Month: month.Format(monthLayout), FineUZS: cfg.FineUZS, Days: []ReportDay{}, Weeks: []ReportWeek{}, Teachers: []TeacherTotal{}, Penalties: []AdminPenalty{}}
	days, err := q.AdminDays(ctx, ratingdb.AdminDaysParams{Since: date(month), Until: date(month.AddDate(0, 1, 0)), AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return AdminReport{}, err
	}
	for _, d := range days {
		out.Days = append(out.Days, ReportDay{Date: d.LessonDate.Time.Format(dayLayout), Expected: int(d.Expected), Completed: int(d.Completed), Missed: int(d.Missed)})
		out.Totals.Expected += int(d.Expected)
		out.Totals.Completed += int(d.Completed)
		out.Totals.Missed += int(d.Missed)
	}
	weeks, err := q.AdminWeeks(ctx, ratingdb.AdminWeeksParams{Since: date(month), Until: date(month.AddDate(0, 1, 0)), AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return AdminReport{}, err
	}
	for _, w := range weeks {
		out.Weeks = append(out.Weeks, ReportWeek{Week: w.Week.Time.Format(dayLayout), Until: w.Week.Time.AddDate(0, 0, 6).Format(dayLayout),
			NotCounted: notCounted(w.NotCounted, w.Note), Expected: int(w.Expected), Completed: int(w.Completed), Missed: int(w.Missed)})
		out.Totals.Expected += int(w.Expected)
		out.Totals.Completed += int(w.Completed)
		out.Totals.Missed += int(w.Missed)
	}
	rows, err := q.AdminPenalties(ctx, ratingdb.AdminPenaltiesParams{Since: date(month), Until: date(month.AddDate(0, 1, 0)), AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return AdminReport{}, err
	}
	idSet := map[int32]bool{}
	for _, r := range rows {
		for _, id := range r.TeacherIds {
			idSet[id] = true
		}
	}
	ids := make([]int32, 0, len(idSet))
	for id := range idSet {
		ids = append(ids, id)
	}
	names := map[int32]string{}
	teachers, err := q.TeacherNames(ctx, ids)
	if err != nil {
		return AdminReport{}, err
	}
	for _, t := range teachers {
		names[t.ID] = strings.TrimSpace(t.FirstName + " " + t.LastName)
	}
	totals := map[int32]*TeacherTotal{}
	for _, r := range rows {
		week, until := weekOf(r.Week)
		p := AdminPenalty{ID: r.ID, Date: r.Day.Time.Format(dayLayout), Week: week, Until: until, GroupID: r.GroupID, GroupName: r.GroupName, Office: r.Office,
			StudentName: strings.TrimSpace(r.LastName + " " + r.FirstName), Teachers: []string{}, AmountUZS: int(r.AmountUzs), Status: r.Status, Note: r.ReviewNote}
		if r.ReviewedBy.Valid {
			by, at := r.ReviewedBy.String, r.ReviewedAt.Time.UTC()
			p.ReviewedBy, p.ReviewedAt = &by, &at
		}
		share := int64(r.AmountUzs) / int64(max(1, len(r.TeacherIds)))
		for _, id := range r.TeacherIds {
			p.Teachers = append(p.Teachers, names[id])
			t := totals[id]
			if t == nil {
				t = &TeacherTotal{TeacherID: id, Name: names[id]}
				totals[id] = t
			}
			t.Fines++
			if r.Status == "open" {
				t.Open++
				t.OpenUZS += share
			}
		}
		if r.Status == "open" {
			out.Totals.OpenUZS += int64(r.AmountUzs)
		} else {
			out.Totals.WaivedUZS += int64(r.AmountUzs)
		}
		out.Penalties = append(out.Penalties, p)
	}
	for _, t := range totals {
		out.Teachers = append(out.Teachers, *t)
	}
	sort.Slice(out.Teachers, func(i, j int) bool {
		if out.Teachers[i].OpenUZS != out.Teachers[j].OpenUZS {
			return out.Teachers[i].OpenUZS > out.Teachers[j].OpenUZS
		}
		return out.Teachers[i].Name < out.Teachers[j].Name
	})
	return out, nil
}

// ReviewPenalty waives a fine (status waived) or opens it again, with a
// note. ErrNotFound if it isn't one of the admin's branches.
func (s *Service) ReviewPenalty(ctx context.Context, sc scope.Offices, by string, id int64, status, note string) error {
	if status != "open" && status != "waived" {
		return &InputError{"the status is open or waived"}
	}
	note = cleanText(note)
	if utf8.RuneCountInString(note) > 500 {
		return &InputError{"a note is at most 500 characters"}
	}
	n, err := ratingdb.New(s.pool).ReviewPenalty(ctx, ratingdb.ReviewPenaltyParams{ID: id, Status: status, ReviewedBy: pgtype.Text{String: by, Valid: true}, ReviewNote: note, AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// PenaltiesCSV writes a month's fines as a sheet a spreadsheet opens.
func (s *Service) PenaltiesCSV(ctx context.Context, sc scope.Offices, month time.Time, w io.Writer) error {
	rep, err := s.AdminReport(ctx, sc, month)
	if err != nil {
		return err
	}
	if _, err := w.Write([]byte("\xef\xbb\xbf")); err != nil { // so Excel reads it as UTF-8
		return err
	}
	c := csv.NewWriter(w)
	_ = c.Write([]string{"Date", "Branch", "Group", "Teachers", "Student", "Amount (UZS)", "Status", "Reviewed by", "Note", "Week of"})
	for _, p := range rep.Penalties {
		by := ""
		if p.ReviewedBy != nil {
			by = *p.ReviewedBy
		}
		week := "" // a lesson's
		if p.Week != nil {
			week = *p.Week
		}
		_ = c.Write([]string{p.Date, p.Office, p.GroupName, strings.Join(p.Teachers, ", "), p.StudentName, strconv.Itoa(p.AmountUZS), p.Status, by, p.Note, week})
	}
	_ = c.Write(nil)
	_ = c.Write([]string{"Teacher", "Fines", "Not waived", "To pay (UZS)"})
	for _, t := range rep.Teachers {
		_ = c.Write([]string{t.Name, strconv.Itoa(t.Fines), strconv.Itoa(t.Open), strconv.FormatInt(t.OpenUZS, 10)})
	}
	c.Flush()
	return c.Error()
}

// GetSettings reads the rules.
func (s *Service) GetSettings(ctx context.Context) (Settings, error) {
	s.forget()
	return s.settings(ctx)
}

// SaveSettings changes the rules. They apply from now: to the months as they
// are computed, and to what closes and is fined after.
func (s *Service) SaveSettings(ctx context.Context, by string, in Settings) (Settings, error) {
	switch {
	case !(in.Alpha > 0 && in.Alpha <= 1) || math.IsNaN(in.Alpha):
		return Settings{}, &InputError{"the newest rating's weight is above 0 and at most 1"}
	case in.MinRatings < 1 || in.MinRatings > 31:
		return Settings{}, &InputError{"ratings for a group to count: 1 to 31"}
	case in.MinGroups < 1 || in.MinGroups > 10:
		return Settings{}, &InputError{"groups for a place: 1 to 10"}
	case in.Top < 3 || in.Top > 200:
		return Settings{}, &InputError{"the board shows 3 to 200 places"}
	case in.EditDays < 0 || in.EditDays > 14:
		return Settings{}, &InputError{"days a lesson stays open after its own: 0 to 14"}
	case in.RequiredPerWeek < 1 || in.RequiredPerWeek > 7:
		return Settings{}, &InputError{"lessons a week that must be rated: 1 to 7"}
	case in.FineUZS < 0 || in.FineUZS > 10_000_000:
		return Settings{}, &InputError{"the fine is 0 to 10,000,000 UZS"}
	case in.ReminderHour < 0 || in.ReminderHour > 23:
		return Settings{}, &InputError{"the reminder's hour is 0 to 23"}
	}
	// The weeks begun already keep the extra days they were given: fewer
	// count from the next week on (29.12).
	old, err := s.freshSettings(ctx)
	if err != nil {
		return Settings{}, err
	}
	q := ratingdb.New(s.pool)
	if in.EditDays < old.EditDays {
		for _, sp := range s.openWeeks(old, s.now()) {
			if err := q.KeepWeekDays(ctx, ratingdb.KeepWeekDaysParams{Week: date(sp.week), EditDays: pgtype.Int2{Int16: int16(old.EditDays), Valid: true}}); err != nil { //nolint:gosec // 0 to 14
				return Settings{}, err
			}
		}
	}
	err = q.SaveSettings(ctx, ratingdb.SaveSettingsParams{Alpha: in.Alpha, MinRatings: int16(in.MinRatings), MinGroups: int16(in.MinGroups), Top: int16(in.Top),
		EditDays: int16(in.EditDays), RequiredPerWeek: int16(in.RequiredPerWeek), FineUzs: int32(in.FineUZS), ReminderHour: int16(in.ReminderHour), UpdatedBy: by})
	if err != nil {
		return Settings{}, err
	}
	s.forget()
	return s.settings(ctx)
}

// HiddenStudent is a student kept off the board, or one found to keep off.
type HiddenStudent struct {
	ClientID  int32      `json:"client_id"`
	FirstName string     `json:"first_name"`
	LastName  string     `json:"last_name"`
	Hidden    bool       `json:"hidden"`
	HiddenBy  *string    `json:"hidden_by"`
	HiddenAt  *time.Time `json:"hidden_at"`
}

// Hidden lists the students kept off the board; with a name to look for
// (two letters or more), the students found, hidden or not.
func (s *Service) Hidden(ctx context.Context, sc scope.Offices, find string) ([]HiddenStudent, error) {
	q := ratingdb.New(s.pool)
	out := []HiddenStudent{}
	if find = cleanText(find); utf8.RuneCountInString(find) >= 2 {
		rows, err := q.FindStudents(ctx, ratingdb.FindStudentsParams{AllOffices: sc.All, OfficeIds: sc.List(), Q: find})
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			out = append(out, HiddenStudent{ClientID: r.ClientID, FirstName: r.FirstName, LastName: r.LastName, Hidden: r.Hidden})
		}
		return out, nil
	}
	rows, err := q.HiddenStudents(ctx, ratingdb.HiddenStudentsParams{AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		by, at := r.HiddenBy, r.HiddenAt.Time.UTC()
		out = append(out, HiddenStudent{ClientID: r.ClientID, FirstName: r.FirstName, LastName: r.LastName, Hidden: true, HiddenBy: &by, HiddenAt: &at})
	}
	return out, nil
}

// SetHidden keeps a student off the board, or lets them back.
func (s *Service) SetHidden(ctx context.Context, sc scope.Offices, by string, student int32, hidden bool) error {
	q := ratingdb.New(s.pool)
	ok, err := q.StudentInScope(ctx, ratingdb.StudentInScopeParams{ID: student, AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	if hidden {
		err = q.Hide(ctx, ratingdb.HideParams{StudentClientID: student, HiddenBy: by})
	} else {
		err = q.Unhide(ctx, student)
	}
	if err != nil {
		return err
	}
	s.forget()
	return nil
}

// The admins' routes -------------------------------------------------------------

// RegisterAdmin adds the admin panel's routes: rating guards the rating's
// (calendars, missed ratings, the rules), grades the term grades (the
// exams' right, spec 13.1).
func (h *Handler) RegisterAdmin(mux *http.ServeMux, rating, grades func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /v1/admin/rating/settings", rating(h.adminSettings))
	mux.HandleFunc("PUT /v1/admin/rating/settings", rating(h.adminSaveSettings))
	mux.HandleFunc("PUT /v1/admin/rating/weekly", rating(h.adminSaveWeekly))
	mux.HandleFunc("GET /v1/admin/rating/weeks", rating(h.adminWeeks))
	mux.HandleFunc("PUT /v1/admin/rating/weeks/{week}/off", rating(h.adminWeekOff))
	mux.HandleFunc("DELETE /v1/admin/rating/weeks/{week}/off", rating(h.adminWeekOn))
	mux.HandleFunc("GET /v1/admin/rating/groups", rating(h.adminGroups))
	mux.HandleFunc("PUT /v1/admin/rating/groups/{id}", rating(h.adminSetRequired))
	mux.HandleFunc("PUT /v1/admin/rating/groups/{id}/exceptions/{date}", rating(h.adminSetException))
	mux.HandleFunc("DELETE /v1/admin/rating/groups/{id}/exceptions/{date}", rating(h.adminDeleteException))
	mux.HandleFunc("GET /v1/admin/rating/report", rating(h.adminReport))
	mux.HandleFunc("GET /v1/admin/rating/penalties.csv", rating(h.adminCSV))
	mux.HandleFunc("POST /v1/admin/rating/penalties/{id}/review", rating(h.adminReview))
	mux.HandleFunc("POST /v1/admin/rating/settle", rating(h.adminSettle))
	mux.HandleFunc("GET /v1/admin/rating/hidden", rating(h.adminHidden))
	mux.HandleFunc("PUT /v1/admin/rating/hidden/{client_id}", rating(h.adminSetHidden))
	mux.HandleFunc("GET /v1/admin/term-grades", grades(h.adminGrades))
	mux.HandleFunc("PUT /v1/admin/term-grades", grades(h.adminSaveGrades))
}

// adminScope is the signed-in admin's branches, narrowed to ?office_id= when
// the page asks for one (one outside their branches yields nothing).
func adminScope(r *http.Request) scope.Offices {
	p, _ := admin.PrincipalFrom(r.Context())
	sc := p.Scope()
	if v := r.URL.Query().Get("office_id"); v != "" {
		id, err := strconv.ParseInt(v, 10, 32)
		if err != nil || !sc.Has(int32(id)) {
			return scope.Offices{IDs: []int32{}}
		}
		return scope.Offices{IDs: []int32{int32(id)}}
	}
	return sc
}

func (h *Handler) adminSettings(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.GetSettings(r.Context())
	if err != nil {
		h.fail(w, r, "rating settings", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, h.settingsView(out))
}

func (h *Handler) adminSaveSettings(w http.ResponseWriter, r *http.Request) {
	var in Settings
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.SaveSettings(r.Context(), p.Name, in)
	if err != nil {
		h.fail(w, r, "save rating settings", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, h.settingsView(out))
}

func (h *Handler) adminGroups(w http.ResponseWriter, r *http.Request) {
	sc := adminScope(r)
	out, err := h.svc.AdminGroups(r.Context(), sc, h.today())
	if err != nil {
		h.fail(w, r, "rating groups", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"today": h.today().Format(dayLayout), "groups": out})
}

func (h *Handler) adminSetRequired(w http.ResponseWriter, r *http.Request) {
	group, ok := h.group(w, r)
	if !ok {
		return
	}
	var in struct {
		Required bool `json:"required"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	if err := h.svc.SetRequired(r.Context(), p.Scope(), p.Name, group, in.Required); err != nil {
		h.fail(w, r, "rating required", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) adminSetException(w http.ResponseWriter, r *http.Request) {
	group, ok := h.group(w, r)
	if !ok {
		return
	}
	day, ok := h.dayOf(w, r, r.PathValue("date"))
	if !ok {
		return
	}
	var in struct {
		Action string `json:"action"`
		Reason string `json:"reason"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	if err := h.svc.SetException(r.Context(), p.Scope(), p.Name, group, day, h.today(), in.Action, in.Reason); err != nil {
		h.fail(w, r, "rating exception", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) adminDeleteException(w http.ResponseWriter, r *http.Request) {
	group, ok := h.group(w, r)
	if !ok {
		return
	}
	day, ok := h.dayOf(w, r, r.PathValue("date"))
	if !ok {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	if err := h.svc.DeleteException(r.Context(), p.Scope(), group, day, h.today()); err != nil {
		h.fail(w, r, "delete rating exception", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) adminReport(w http.ResponseWriter, r *http.Request) {
	month, ok := h.monthOf(w, r)
	if !ok {
		return
	}
	sc := adminScope(r)
	out, err := h.svc.AdminReport(r.Context(), sc, month)
	if err != nil {
		h.fail(w, r, "rating report", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) adminCSV(w http.ResponseWriter, r *http.Request) {
	month, ok := h.monthOf(w, r)
	if !ok {
		return
	}
	sc := adminScope(r)
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="missed-ratings-%s.csv"`, month.Format(monthLayout)))
	if err := h.svc.PenaltiesCSV(r.Context(), sc, month, w); err != nil {
		httpx.Logger(r.Context()).Error("rating csv", "error", err)
	}
}

func (h *Handler) adminReview(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpx.NotFound(w, r)
		return
	}
	var in struct {
		Status string `json:"status"`
		Note   string `json:"note"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	if err := h.svc.ReviewPenalty(r.Context(), p.Scope(), p.Name, id, in.Status, in.Note); err != nil {
		h.fail(w, r, "review fine", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// adminSettle runs the night's work now: the fines for what has closed.
func (h *Handler) adminSettle(w http.ResponseWriter, r *http.Request) {
	fines, err := h.svc.Settle(r.Context(), h.today())
	if err != nil {
		h.fail(w, r, "settle ratings", err)
		return
	}
	weekly, err := h.svc.SettleWeeks(r.Context(), h.now())
	if err != nil {
		h.fail(w, r, "settle weekly ratings", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"fines": fines + weekly})
}

func (h *Handler) adminHidden(w http.ResponseWriter, r *http.Request) {
	sc := adminScope(r)
	out, err := h.svc.Hidden(r.Context(), sc, r.URL.Query().Get("q"))
	if err != nil {
		h.fail(w, r, "hidden students", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"students": out})
}

func (h *Handler) adminSetHidden(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("client_id"), 10, 32)
	if err != nil {
		httpx.NotFound(w, r)
		return
	}
	var in struct {
		Hidden bool `json:"hidden"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	if err := h.svc.SetHidden(r.Context(), p.Scope(), p.Name, int32(id), in.Hidden); err != nil {
		h.fail(w, r, "hide student", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) adminGrades(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	group, err := strconv.ParseInt(q.Get("group_id"), 10, 32)
	if err != nil {
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalidRating, "group_id is a group's id")
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.GradeSheet(r.Context(), p.Scope(), int32(group), q.Get("year"), q.Get("term"), h.today())
	if err != nil {
		h.fail(w, r, "term grades", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) adminSaveGrades(w http.ResponseWriter, r *http.Request) {
	var in struct {
		GroupID      int32        `json:"group_id"`
		AcademicYear string       `json:"academic_year"`
		Term         string       `json:"term"`
		Maximum      int          `json:"maximum"`
		AwardedOn    string       `json:"awarded_on"`
		Grades       []GradeInput `json:"grades"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	on, ok := h.dayOf(w, r, in.AwardedOn)
	if !ok {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.SaveGrades(r.Context(), p.Scope(), p.Name, in.GroupID, in.AcademicYear, in.Term, in.Maximum, on, h.today(), in.Grades)
	if err != nil {
		h.fail(w, r, "save term grades", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

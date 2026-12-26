package admin

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/admin/admindb"
	"github.com/nazacd/makonbook-api/internal/attendance"
	"github.com/nazacd/makonbook-api/internal/lessons"
	"github.com/nazacd/makonbook-api/internal/parents"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
	"github.com/nazacd/makonbook-api/internal/practice"
)

// Panel is what the admin pages read and change, through the features that
// own the data. Every call passes the admin's branches (Principal.Scope).
type Panel struct {
	Lessons    *lessons.Service
	Attendance *attendance.Service
	People     *people.Directory
	Practice   *practice.Service
	Parents    *parents.Service
	// SawNetwork notes that the office uses the panel from a network (nil: no).
	SawNetwork func(*http.Request)
	Location   *time.Location // school time zone, for "today"
	// WriteEnabled: attendance is really written to HolliHop (not dry run).
	WriteEnabled bool
	// MergeWebAccount folds a self-made student account into the HolliHop
	// person whose number it holds (auth.Service.MergeWebAccount); it
	// answers auth.ErrNotMergeable when they aren't as the admin saw them.
	MergeWebAccount func(ctx context.Context, from int32, toKind string, toID int32, phone string) error
	// ErrNotMergeable is MergeWebAccount's refusal.
	ErrNotMergeable error
}

// Error codes of the panel's pages (see api/openapi.yaml).
const (
	CodeRoleProtected   = "role_protected"
	CodeSelf            = "own_access"
	CodeFired           = "fired"
	CodeUsernameTaken   = "username_taken"
	CodeInvalidUsername = "invalid_username"
)

// maxReportDays bounds a report's date range.
const maxReportDays = 366

func (h *Handler) registerPanel(mux *http.ServeMux) {
	attendance, hh := h.Need(RightAttendance), h.Need(RightHolliHop)
	mux.HandleFunc("GET /v1/admin/lessons", attendance(h.lessons))
	mux.HandleFunc("GET /v1/admin/attendance/sessions/{id}", attendance(h.session))
	mux.HandleFunc("PUT /v1/admin/attendance/sessions/{id}/marks/{client_id}", attendance(h.setMark))
	mux.HandleFunc("GET /v1/admin/reports/corrections", attendance(h.corrections))
	mux.HandleFunc("GET /v1/admin/hollihop/writes", hh(h.writes))
	mux.HandleFunc("POST /v1/admin/hollihop/writes/{id}/retry", hh(h.retryWrite))
	mux.HandleFunc("GET /v1/admin/data-quality", hh(h.dataQuality))
	mux.HandleFunc("PUT /v1/admin/teachers/{id}/phone-said", hh(h.sayPhone))
	mux.HandleFunc("DELETE /v1/admin/teachers/{id}/phone-said", hh(h.takeBackPhone))
	mux.HandleFunc("POST /v1/admin/data-quality/issues/{id}/merge", h.Need(RightMergeAccounts)(h.mergeWebAccount))

	access := h.Need(RightAccess)
	mux.HandleFunc("GET /v1/admin/access", access(h.accessList))
	mux.HandleFunc("GET /v1/admin/access/history", access(h.accessHistory))
	mux.HandleFunc("PUT /v1/admin/access/{member_type}/{member_id}", access(h.grant))
	mux.HandleFunc("DELETE /v1/admin/access/{member_type}/{member_id}", access(h.revoke))
	mux.HandleFunc("GET /v1/admin/staff", access(h.staff))
	mux.HandleFunc("POST /v1/admin/accounts", access(h.createAccount))
	mux.HandleFunc("POST /v1/admin/accounts/{id}/setup", access(h.newSetupLink))

	h.registerPractice(mux)
	h.registerParents(mux)
}

// scopeOf is the signed-in admin's branches, narrowed to ?office_id= if the
// page asks for one branch (one outside their branches yields nothing).
func scopeOf(r *http.Request) (scope.Offices, bool) {
	p, _ := PrincipalFrom(r.Context())
	sc := p.Scope()
	v := r.URL.Query().Get("office_id")
	if v == "" {
		return sc, true
	}
	id, err := strconv.ParseInt(v, 10, 32)
	if err != nil {
		return sc, false
	}
	if !sc.Has(int32(id)) {
		return scope.Offices{IDs: []int32{}}, true
	}
	return scope.Offices{IDs: []int32{int32(id)}}, true
}

type lessonsResponse struct {
	Date    string                 `json:"date"`
	Lessons []lessons.OfficeLesson `json:"lessons"`
}

func (h *Handler) lessons(w http.ResponseWriter, r *http.Request) {
	sc, ok := scopeOf(r)
	day, okDay := h.day(r.URL.Query().Get("date"))
	if !ok || !okDay {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "date is YYYY-MM-DD; office_id is a number")
		return
	}
	list, err := h.panel.Lessons.OfficeLessons(r.Context(), sc, day)
	if err != nil {
		h.internal(w, r, "office lessons", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, lessonsResponse{Date: day.Format(time.DateOnly), Lessons: list})
}

func (h *Handler) session(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	s, err := h.panel.Attendance.AdminSession(r.Context(), p.Scope(), r.PathValue("id"))
	h.respondSession(w, r, s, err)
}

type markRequest struct {
	State string `json:"state"`
}

func (h *Handler) setMark(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	clientID, err := strconv.ParseInt(r.PathValue("client_id"), 10, 32)
	if err != nil {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "no such student")
		return
	}
	var req markRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	actor := attendance.Actor{ID: p.MemberID, MemberType: p.MemberType, Name: p.Name}
	s, err := h.panel.Attendance.AdminSetMark(r.Context(), p.Scope(), actor, r.PathValue("id"), int32(clientID), req.State)
	h.respondSession(w, r, s, err)
}

func (h *Handler) respondSession(w http.ResponseWriter, r *http.Request, s attendance.AdminSession, err error) {
	switch {
	case errors.Is(err, attendance.ErrNotFound):
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, err.Error())
	case errors.Is(err, attendance.ErrNotInRoster):
		httpx.WriteError(w, r, http.StatusNotFound, attendance.CodeNotInRoster, err.Error())
	case errors.Is(err, attendance.ErrBadState):
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, err.Error())
	case err != nil:
		h.internal(w, r, "admin attendance", err)
	default:
		httpx.WriteJSON(w, r, http.StatusOK, s)
	}
}

type correctionsResponse struct {
	From     string                          `json:"from"`
	To       string                          `json:"to"`
	Teachers []attendance.TeacherCorrections `json:"teachers"`
	Changes  []attendance.Correction         `json:"changes"`
}

// corrections: lessons from..to (default: the last 30 days).
func (h *Handler) corrections(w http.ResponseWriter, r *http.Request) {
	sc, ok := scopeOf(r)
	q := r.URL.Query()
	to, okTo := h.day(q.Get("to"))
	from := to.AddDate(0, 0, -29)
	okFrom := true
	if q.Get("from") != "" {
		from, okFrom = h.day(q.Get("from"))
	}
	var teacherID int64
	var err error
	if v := q.Get("teacher_id"); v != "" {
		teacherID, err = strconv.ParseInt(v, 10, 32)
	}
	if !ok || !okTo || !okFrom || err != nil || from.After(to) || to.Sub(from) > maxReportDays*24*time.Hour {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "from and to are YYYY-MM-DD, from ≤ to, at most a year apart")
		return
	}
	teachers, changes, err := h.panel.Attendance.CorrectionsReport(r.Context(), sc, from, to, int32(teacherID))
	if err != nil {
		h.internal(w, r, "corrections report", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, correctionsResponse{
		From: from.Format(time.DateOnly), To: to.Format(time.DateOnly), Teachers: teachers, Changes: changes,
	})
}

type writesResponse struct {
	WritingEnabled bool                  `json:"writing_enabled"` // false: dry run, nothing is sent
	Counts         map[string]int32      `json:"counts"`
	Writes         []attendance.WriteRow `json:"writes"`
}

// writes lists writes to HolliHop with ?status= (comma-separated; default
// the ones that need a person: failed, set_manually).
func (h *Handler) writes(w http.ResponseWriter, r *http.Request) {
	sc, ok := scopeOf(r)
	statuses := []string{"failed", "set_manually"}
	if v := r.URL.Query().Get("status"); v != "" {
		statuses = strings.Split(v, ",")
		for _, st := range statuses {
			if !validWriteStatus(st) {
				ok = false
			}
		}
	}
	if !ok {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "status is a comma-separated list of: "+strings.Join(attendance.WriteStatuses, ", "))
		return
	}
	counts, rows, err := h.panel.Attendance.Writes(r.Context(), sc, statuses)
	if err != nil {
		h.internal(w, r, "writes", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, writesResponse{WritingEnabled: h.panel.WriteEnabled, Counts: counts, Writes: rows})
}

func validWriteStatus(s string) bool {
	for _, v := range attendance.WriteStatuses {
		if s == v {
			return true
		}
	}
	return false
}

func (h *Handler) retryWrite(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err == nil {
		err = h.panel.Attendance.RetryWrite(r.Context(), p.Scope(), id)
	} else {
		err = attendance.ErrNotFound
	}
	switch {
	case errors.Is(err, attendance.ErrNotFound):
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "no failed write with this id (a newer one may have replaced it)")
	case err != nil:
		h.internal(w, r, "retry write", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

type dataQualityResponse struct {
	Groups []lessons.GroupIssue `json:"groups"` // groups to fix in HolliHop
	Issues []people.OpenIssue   `json:"issues"` // people who can't sign in
	// ParentNumbers: whether HolliHop lets the system write to the parents.
	ParentNumbers people.SystemNumbers `json:"parent_numbers"`
	// TeachersWithoutPhone: teachers whose students' parents see no number to
	// call (spec 12.7).
	TeachersWithoutPhone []people.TeacherWithoutPhone `json:"teachers_without_phone"`
	// SaidPhones: numbers the office said are the teachers', or aren't.
	// FamilyPhones: shown though a student of the same surname has them too.
	SaidPhones   []people.SaidPhone   `json:"said_phones"`
	FamilyPhones []people.FamilyPhone `json:"family_phones"`
	// WithoutAttendance: groups whose attendance nobody takes in the app.
	WithoutAttendance attendance.Without `json:"without_attendance"`
}

// dataQuality is what admins should fix in HolliHop: groups (no teacher,
// or finished but never closed) and people's phone numbers.
func (h *Handler) dataQuality(w http.ResponseWriter, r *http.Request) {
	sc, ok := scopeOf(r)
	if !ok {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "office_id is a number")
		return
	}
	today, _ := h.day("")
	groups, err := h.panel.Lessons.GroupIssues(r.Context(), sc, today)
	if err != nil {
		h.internal(w, r, "group issues", err)
		return
	}
	issues, err := h.panel.People.OpenIssues(r.Context(), sc)
	if err != nil {
		h.internal(w, r, "data quality", err)
		return
	}
	numbers, err := h.panel.People.SystemNumbers(r.Context(), sc)
	if err != nil {
		h.internal(w, r, "parents' numbers", err)
		return
	}
	silent, err := h.panel.People.TeachersWithoutPhone(r.Context(), sc, today)
	if err != nil {
		h.internal(w, r, "teachers without a phone", err)
		return
	}
	said, err := h.panel.People.SaidPhones(r.Context(), sc, today)
	if err != nil {
		h.internal(w, r, "what was said of teachers' phones", err)
		return
	}
	family, err := h.panel.People.FamilyPhones(r.Context(), sc, today)
	if err != nil {
		h.internal(w, r, "teachers' family phones", err)
		return
	}
	without, err := h.panel.Attendance.Without(r.Context(), sc, today)
	if err != nil {
		h.internal(w, r, "groups without attendance", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, dataQualityResponse{Groups: groups, Issues: issues, ParentNumbers: numbers, TeachersWithoutPhone: silent,
		SaidPhones: said, FamilyPhones: family, WithoutAttendance: without})
}

// sayPhone: the office says of a number somebody else has too that it is the
// teacher's, or that it isn't (spec 12.7).
func (h *Handler) sayPhone(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	var req struct {
		Phone  string `json:"phone"`
		Theirs *bool  `json:"theirs"`
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 32)
	if err != nil {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "no such teacher")
		return
	}
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	if req.Theirs == nil {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "theirs: true or false")
		return
	}
	today, _ := h.day("")
	h.phoneSaid(w, r, h.panel.People.SayPhone(r.Context(), p.Scope(), p.Name, int32(id), req.Phone, *req.Theirs, today))
}

// takeBackPhone takes that word back.
func (h *Handler) takeBackPhone(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 32)
	if err != nil {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "no such teacher")
		return
	}
	today, _ := h.day("")
	h.phoneSaid(w, r, h.panel.People.TakeBackPhone(r.Context(), p.Scope(), int32(id), today))
}

func (h *Handler) phoneSaid(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, people.ErrNotFound):
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "no such teacher in your branches")
	case errors.Is(err, people.ErrNotTheirNumber):
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, "not_their_number", "neither HolliHop nor the employees' list has this number for the teacher now")
	case err != nil:
		h.internal(w, r, "a teacher's phone", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// CodeNotMergeable: the accounts of a self_account_conflict issue changed
// since the page was loaded (see api/openapi.yaml).
const CodeNotMergeable = "not_mergeable"

// mergeWebAccount settles an open self_account_conflict issue (RightMergeAccounts):
// the self-made account holding the person's number is merged into them.
func (h *Handler) mergeWebAccount(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "no such issue")
		return
	}
	issues, err := h.panel.People.OpenIssues(r.Context(), scope.Offices{All: true})
	if err != nil {
		h.internal(w, r, "merge: issues", err)
		return
	}
	i := slices.IndexFunc(issues, func(x people.OpenIssue) bool { return x.ID == id && x.Kind == people.IssueSelfAccount })
	if i < 0 {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "no such open issue about a web account's number")
		return
	}
	issue := issues[i]
	phone, ok := people.NormalizePhone(issue.Phone)
	var from int32
	if ok {
		from, err = h.panel.People.SelfStudentByPhone(r.Context(), phone)
	}
	if !ok || errors.Is(err, people.ErrNotFound) {
		httpx.WriteError(w, r, http.StatusConflict, CodeNotMergeable, "no web account has this number any more: the next sync settles it")
		return
	} else if err != nil {
		h.internal(w, r, "merge: web account", err)
		return
	}
	err = h.panel.MergeWebAccount(r.Context(), from, issue.PersonKind, issue.PersonID, phone)
	switch {
	case h.panel.ErrNotMergeable != nil && errors.Is(err, h.panel.ErrNotMergeable):
		httpx.WriteError(w, r, http.StatusConflict, CodeNotMergeable, "the accounts changed since this page was loaded: reload it")
	case err != nil:
		h.internal(w, r, "merge", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// Access is one entry of the access list.
type Access struct {
	MemberType  string     `json:"member_type"`
	MemberID    int32      `json:"member_id"`
	Name        string     `json:"name"`
	Role        Role       `json:"role"`
	Offices     []Office   `json:"offices"` // an admin's branches; empty for the other roles
	GrantedAt   time.Time  `json:"granted_at"`
	LastLoginAt *time.Time `json:"last_login_at"`
	// CanChange: the reader may change or remove them (not themselves, and
	// only a role their own may give).
	CanChange bool `json:"can_change"`
	// A SATMAKON account's (member_type Account; spec 13.2): its username,
	// whether its password is set, and until when its setup link works.
	Username       *string    `json:"username,omitempty"`
	PasswordSet    *bool      `json:"password_set,omitempty"`
	SetupExpiresAt *time.Time `json:"setup_expires_at,omitempty"`
}

type accessResponse struct {
	Access []Access `json:"access"`
	// Grantable: the roles the reader may give, from the top.
	Grantable []Role `json:"grantable"`
}

func (h *Handler) officeNames(ctx context.Context) (map[int32]string, error) {
	offices, err := h.svc.Offices(ctx)
	if err != nil {
		return nil, err
	}
	names := make(map[int32]string, len(offices))
	for _, o := range offices {
		names[o.ID] = o.Name
	}
	return names, nil
}

func officesOf(ids []int32, names map[int32]string) []Office {
	out := make([]Office, 0, len(ids))
	for _, id := range ids {
		out = append(out, Office{ID: id, Name: names[id]})
	}
	return out
}

func (h *Handler) accessList(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	list, err := h.svc.List(r.Context())
	if err != nil {
		h.internal(w, r, "access list", err)
		return
	}
	names, err := h.officeNames(r.Context())
	if err != nil {
		h.internal(w, r, "offices", err)
		return
	}
	accounts, err := h.svc.Accounts(r.Context())
	if err != nil {
		h.internal(w, r, "accounts", err)
		return
	}
	byID := make(map[int32]admindb.AdminAccount, len(accounts))
	for _, a := range accounts {
		byID[a.ID] = a
	}
	out := make([]Access, 0, len(list))
	for _, a := range list {
		e := Access{MemberType: a.MemberType, MemberID: a.MemberID, Name: a.Name, Role: Role(a.Role),
			Offices: officesOf(a.OfficeIds, names), GrantedAt: a.GrantedAt.Time,
			CanChange: !p.Is(a.MemberType, a.MemberID) && p.Role.CanGrant(Role(a.Role))}
		if a.LastLoginAt.Valid {
			t := a.LastLoginAt.Time
			e.LastLoginAt = &t
		}
		if acc, ok := byID[a.MemberID]; ok && a.MemberType == TypeAccount {
			set := acc.PasswordHash.Valid
			e.Username, e.PasswordSet = &acc.Username, &set
			if acc.SetupExpiresAt.Valid {
				t := acc.SetupExpiresAt.Time
				e.SetupExpiresAt = &t
			}
		}
		out = append(out, e)
	}
	httpx.WriteJSON(w, r, http.StatusOK, accessResponse{Access: out, Grantable: p.Role.Grantable()})
}

// AccessChange is one change of the access list: someone given access,
// their role or branches changed, or their access taken away.
type AccessChange struct {
	At         time.Time `json:"at"`
	By         string    `json:"by"` // who did it; empty for the server command
	MemberType string    `json:"member_type"`
	MemberID   int32     `json:"member_id"`
	Name       string    `json:"name"`
	RoleBefore *Role     `json:"role_before"` // null: had no access
	RoleAfter  *Role     `json:"role_after"`  // null: access taken away
	Before     []Office  `json:"offices_before"`
	After      []Office  `json:"offices_after"`
}

type historyResponse struct {
	Changes []AccessChange `json:"changes"`
}

// accessHistory lists the latest 200 changes, newest first.
func (h *Handler) accessHistory(w http.ResponseWriter, r *http.Request) {
	list, err := h.svc.Changes(r.Context(), 200)
	if err != nil {
		h.internal(w, r, "access history", err)
		return
	}
	names, err := h.officeNames(r.Context())
	if err != nil {
		h.internal(w, r, "offices", err)
		return
	}
	role := func(t pgtype.Text) *Role {
		if !t.Valid {
			return nil
		}
		r := Role(t.String)
		return &r
	}
	out := make([]AccessChange, 0, len(list))
	for _, c := range list {
		out = append(out, AccessChange{
			At: c.At.Time, By: c.ByName, MemberType: c.MemberType, MemberID: c.MemberID, Name: c.Name,
			RoleBefore: role(c.RoleBefore), RoleAfter: role(c.RoleAfter),
			Before: officesOf(c.OfficesBefore, names), After: officesOf(c.OfficesAfter, names),
		})
	}
	httpx.WriteJSON(w, r, http.StatusOK, historyResponse{Changes: out})
}

// grantRequest: the role, and an admin's branches (ignored for the others).
type grantRequest struct {
	Role      Role    `json:"role"`
	OfficeIDs []int32 `json:"office_ids"`
}

// member reads {member_type}/{member_id}: "employee", "teacher" or
// "account", and an id.
func member(r *http.Request) (string, int32, bool) {
	var typ string
	switch r.PathValue("member_type") {
	case "employee":
		typ = TypeEmployee
	case "teacher":
		typ = TypeTeacher
	case "account":
		typ = TypeAccount
	}
	id, err := strconv.ParseInt(r.PathValue("member_id"), 10, 32)
	return typ, int32(id), typ != "" && err == nil && id > 0
}

func (h *Handler) grant(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	typ, id, ok := member(r)
	if !ok {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "use /v1/admin/access/employee/{id}, /teacher/{id} or /account/{id}")
		return
	}
	var req grantRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	if _, err := h.svc.GrantAs(r.Context(), p, typ, id, req.Role, req.OfficeIDs); err != nil {
		h.accessError(w, r, err)
		return
	}
	h.accessList(w, r)
}

func (h *Handler) revoke(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	typ, id, ok := member(r)
	if !ok {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "use /v1/admin/access/employee/{id}, /teacher/{id} or /account/{id}")
		return
	}
	if err := h.svc.RevokeAs(r.Context(), p, typ, id); err != nil {
		h.accessError(w, r, err)
		return
	}
	h.accessList(w, r)
}

func (h *Handler) accessError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrUnknownTeacher), errors.Is(err, ErrUnknownEmployee):
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, err.Error())
	case errors.Is(err, ErrFired):
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeFired, err.Error())
	case errors.Is(err, ErrRoleProtected):
		httpx.WriteError(w, r, http.StatusForbidden, CodeRoleProtected, err.Error())
	case errors.Is(err, ErrSelf):
		httpx.WriteError(w, r, http.StatusForbidden, CodeSelf, err.Error())
	case errors.Is(err, ErrInvalid), errors.Is(err, ErrUnknownOffice), errors.Is(err, ErrUnknownRole):
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, err.Error())
	case errors.Is(err, ErrUsernameFormat):
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalidUsername, err.Error())
	case errors.Is(err, ErrAccountName):
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, err.Error())
	case errors.Is(err, ErrUsernameTaken):
		httpx.WriteError(w, r, http.StatusConflict, CodeUsernameTaken, err.Error())
	case errors.Is(err, ErrUnavailable):
		httpx.WriteError(w, r, http.StatusServiceUnavailable, httpx.CodeUnavailable, ErrUnavailable.Error())
	default:
		h.internal(w, r, "access", err)
	}
}

// accountRequest makes a SATMAKON account: who, and the role to give.
type accountRequest struct {
	Username  string  `json:"username"`
	Name      string  `json:"name"`
	Role      Role    `json:"role"`
	OfficeIDs []int32 `json:"office_ids"`
}

// SetupLinkResponse is a one-time setup link's token; the panel makes the
// link from it (/setup#<token>) and shows it once.
type SetupLinkResponse struct {
	MemberID  int32     `json:"member_id"`
	Username  string    `json:"username"`
	Name      string    `json:"name"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

func setupLinkResponse(l SetupLink) SetupLinkResponse {
	return SetupLinkResponse{MemberID: l.Account.ID, Username: l.Account.Username, Name: l.Account.Name, Token: l.Token, ExpiresAt: l.ExpiresAt}
}

// createAccount makes a SATMAKON account with a role the reader may give.
func (h *Handler) createAccount(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	var req accountRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	link, err := h.svc.CreateAccount(r.Context(), &p, req.Username, req.Name, req.Role, req.OfficeIDs)
	if err != nil {
		h.accessError(w, r, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusCreated, setupLinkResponse(link))
}

// newSetupLink replaces an account's setup link (a forgotten password).
func (h *Handler) newSetupLink(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 32)
	if err != nil || id <= 0 {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "no such account")
		return
	}
	link, err := h.svc.NewSetupLink(r.Context(), &p, int32(id))
	if err != nil {
		h.accessError(w, r, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, setupLinkResponse(link))
}

// StaffMember is someone found by name to give access to: a HolliHop
// employee, or a teacher.
type StaffMember struct {
	MemberType string   `json:"member_type"` // Employee or Teacher
	ID         int32    `json:"id"`
	Name       string   `json:"name"`
	Position   string   `json:"position"`
	Fired      bool     `json:"fired"`
	Offices    []string `json:"offices"`
}

type staffResponse struct {
	Staff []StaffMember `json:"staff"`
}

// staff searches the teachers and HolliHop's employees (?q= a name; for
// employees also a phone or email).
func (h *Handler) staff(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) < 2 || len(q) > 100 {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "q: 2 to 100 characters")
		return
	}
	found, err := h.svc.FindPeople(r.Context(), q)
	if errors.Is(err, ErrUnavailable) {
		httpx.WriteError(w, r, http.StatusServiceUnavailable, httpx.CodeUnavailable, ErrUnavailable.Error())
		return
	}
	if err != nil {
		h.internal(w, r, "find staff", err)
		return
	}
	out := make([]StaffMember, 0, len(found))
	for _, f := range found {
		out = append(out, StaffMember{MemberType: f.Type, ID: f.ID, Name: f.Name, Position: f.Position, Fired: f.Fired, Offices: append([]string{}, f.Offices...)})
	}
	httpx.WriteJSON(w, r, http.StatusOK, staffResponse{Staff: out})
}

// day parses a date, defaulting to today at the school.
func (h *Handler) day(s string) (time.Time, bool) {
	if s == "" {
		y, m, d := time.Now().In(h.panel.Location).Date()
		return time.Date(y, m, d, 0, 0, 0, 0, time.UTC), true
	}
	t, err := time.Parse(time.DateOnly, s)
	return t, err == nil
}

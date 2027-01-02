package people

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/people/peopledb"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
)

// ErrNotFound means no stored person matches.
var ErrNotFound = errors.New("person not found")

// Person is the view of a student or teacher that other features use.
type Person struct {
	Kind string // KindStudent or KindTeacher
	ID   int32  // students.client_id or teachers.id
	// FirstName and LastName are the names as the person sees their own:
	// the ones they chose (SetNames), else HolliHop's.
	FirstName   string
	LastName    string
	LoginPhone  string // E.164; "" = cannot log in by phone (see data_quality_issues)
	Active      bool
	ActivatedAt time.Time // start of the current active period
	// Registered: a student who signed up themselves and isn't (yet) in
	// HolliHop (spec 21). Everyone else is enrolled.
	Registered bool
	// Office: a support teacher the office added in the panel, with no card
	// in HolliHop (spec 36.6): they teach no group.
	Office bool
}

// Directory is the read API of this feature. Other features (auth,
// attendance) use it instead of querying people tables.
type Directory struct {
	q *peopledb.Queries
}

func NewDirectory(db peopledb.DBTX) *Directory {
	return &Directory{q: peopledb.New(db)}
}

// ByLoginPhone finds the person who may log in with an E.164 number.
func (d *Directory) ByLoginPhone(ctx context.Context, phone string) (Person, error) {
	rows, err := d.q.FindByLoginPhone(ctx, phone)
	if err != nil {
		return Person{}, fmt.Errorf("find by login phone: %w", err)
	}
	// The sync never gives one number to two people; treat a violation of
	// that as "nobody" rather than guessing.
	if len(rows) != 1 {
		return Person{}, ErrNotFound
	}
	r := rows[0]
	p := person(r.Kind, r.ID, r.FirstName, r.LastName, r.LoginPhone, r.DeactivatedAt, r.ActivatedAt)
	p.Registered, p.Office = r.Source == SourceSelf, r.Source == SourceOffice
	return p, nil
}

// Get returns a stored person, active or not. An office account that was
// joined to its HolliHop card (spec 36.6) is the card's teacher.
func (d *Directory) Get(ctx context.Context, kind string, id int32) (Person, error) {
	switch kind {
	case KindStudent:
		r, err := d.q.GetStudent(ctx, id)
		if err != nil {
			return Person{}, notFound(err)
		}
		p := person(kind, r.ClientID, r.FirstName, r.LastName, r.LoginPhone, r.DeactivatedAt, r.ActivatedAt)
		p.Registered = r.Source == SourceSelf
		return p, nil
	case KindTeacher:
		r, err := d.q.GetTeacher(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) && id <= lastOfficeID { // joined to their card a moment ago
			if id, err = d.q.JoinedInto(ctx, strconv.Itoa(int(id))); err == nil {
				r, err = d.q.GetTeacher(ctx, id)
			}
		}
		if err != nil {
			return Person{}, notFound(err)
		}
		p := person(kind, r.ID, r.FirstName, r.LastName, r.LoginPhone, r.DeactivatedAt, r.ActivatedAt)
		p.Office = r.Source == SourceOffice
		return p, nil
	default:
		return Person{}, ErrNotFound
	}
}

func person(kind string, id int32, first, last string, phone pgtype.Text, deactivated, activated pgtype.Timestamptz) Person {
	return Person{
		Kind:        kind,
		ID:          id,
		FirstName:   first,
		LastName:    last,
		LoginPhone:  phone.String,
		Active:      !deactivated.Valid,
		ActivatedAt: activated.Time,
	}
}

// CreateSelfStudent stores a student who signed up themselves (spec 21) with
// their names and verified phone (E.164; "" for none yet), active from now.
// db is the sign-up's transaction. A phone another student already logs in
// with fails with a unique violation.
func CreateSelfStudent(ctx context.Context, db peopledb.DBTX, firstName, lastName, phone string) (int32, error) {
	id, err := peopledb.New(db).InsertSelfStudent(ctx, peopledb.InsertSelfStudentParams{
		FirstName: firstName, LastName: lastName, Phone: pgtype.Text{String: phone, Valid: phone != ""}})
	if err != nil {
		return 0, fmt.Errorf("create self-registered student: %w", err)
	}
	return id, nil
}

// SetSelfPhone gives a registered student without a phone their proved
// number (spec 21.4). ErrNotFound if they aren't one (or have a phone).
func SetSelfPhone(ctx context.Context, db peopledb.DBTX, id int32, phone string) error {
	n, err := peopledb.New(db).SetSelfPhone(ctx, peopledb.SetSelfPhoneParams{Phone: phone, ClientID: id})
	if err != nil {
		return fmt.Errorf("set phone: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// MergeSelfStudent folds a registered student into another person (spec
// 21.4), inside the caller's transaction: their attempts, reviews, parked
// questions, reports, roadmap assessments and choices, notifications, their
// place in the library's books, and (if the other has none) goals and
// onboarding move to toStudent; when the other
// is a teacher (toStudent 0) those that can't move are deleted.
// Then the registered student is removed (the rest cascades).
func MergeSelfStudent(ctx context.Context, db peopledb.DBTX, from, toStudent int32) error {
	q := peopledb.New(db)
	if toStudent != 0 {
		if _, err := db.Exec(ctx, "UPDATE placement_attempts SET student=$1 WHERE student=$2", toStudent, from); err != nil {
			return fmt.Errorf("move Level Checks: %w", err)
		}
		for _, move := range []func(context.Context) error{
			func(ctx context.Context) error {
				return q.MoveStudentAttempts(ctx, peopledb.MoveStudentAttemptsParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				return q.MoveStudentReviews(ctx, peopledb.MoveStudentReviewsParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				return q.MoveStudentGames(ctx, peopledb.MoveStudentGamesParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				return q.MoveStudentDecks(ctx, peopledb.MoveStudentDecksParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				return q.MoveStudentDeckAdds(ctx, peopledb.MoveStudentDeckAddsParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				return q.MoveStudentSavedUniversities(ctx, peopledb.MoveStudentSavedUniversitiesParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				return q.MoveStudentAnswers(ctx, peopledb.MoveStudentAnswersParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				return q.MoveStudentSavedQuestions(ctx, peopledb.MoveStudentSavedQuestionsParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				return q.MoveStudentParked(ctx, peopledb.MoveStudentParkedParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				return q.MoveStudentReports(ctx, peopledb.MoveStudentReportsParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				return q.MoveStudentGoals(ctx, peopledb.MoveStudentGoalsParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				return q.DropClashingAssessments(ctx, peopledb.DropClashingAssessmentsParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				if err := q.DropClashingCompetitionAttempts(ctx, peopledb.DropClashingCompetitionAttemptsParams{ToID: toStudent, FromID: from}); err != nil {
					return err
				}
				return q.MoveStudentAssessments(ctx, peopledb.MoveStudentAssessmentsParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				return q.MoveStudentChoices(ctx, peopledb.MoveStudentChoicesParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				return q.MoveStudentNotifications(ctx, peopledb.MoveStudentNotificationsParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error { return q.DeleteStudentPushPrefs(ctx, from) },
			func(ctx context.Context) error {
				return q.MoveStudentOnboarding(ctx, peopledb.MoveStudentOnboardingParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				return q.CopyStudentLibrary(ctx, peopledb.CopyStudentLibraryParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				return q.MoveStudentXP(ctx, peopledb.MoveStudentXPParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				return q.MoveStudentDays(ctx, peopledb.MoveStudentDaysParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				return q.MoveStudentQuests(ctx, peopledb.MoveStudentQuestsParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				return q.MoveStudentAchievements(ctx, peopledb.MoveStudentAchievementsParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				return q.MoveStudentRoom(ctx, peopledb.MoveStudentRoomParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				return q.MoveStudentRatings(ctx, peopledb.MoveStudentRatingsParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				return q.MoveStudentObligations(ctx, peopledb.MoveStudentObligationsParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				return q.MoveStudentWeekRatings(ctx, peopledb.MoveStudentWeekRatingsParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				return q.MoveStudentWeekObligations(ctx, peopledb.MoveStudentWeekObligationsParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				return q.MoveStudentTermGrades(ctx, peopledb.MoveStudentTermGradesParams{ToID: toStudent, FromID: from})
			},
			func(ctx context.Context) error {
				return q.MoveStudentArena(ctx, peopledb.MoveStudentArenaParams{ToID: toStudent, FromID: from})
			},
		} {
			if err := move(ctx); err != nil {
				return fmt.Errorf("merge %d into %d: %w", from, toStudent, err)
			}
		}
	} else {
		if err := q.DeleteStudentAttempts(ctx, from); err != nil {
			return fmt.Errorf("merge %d: %w", from, err)
		}
		if err := q.DeleteStudentReviews(ctx, from); err != nil {
			return fmt.Errorf("merge %d: %w", from, err)
		}
		if err := q.DeleteStudentNotifications(ctx, from); err != nil {
			return fmt.Errorf("merge %d: %w", from, err)
		}
		if err := q.DeleteStudentPushPrefs(ctx, from); err != nil {
			return fmt.Errorf("merge %d: %w", from, err)
		}
	}
	// Their Arena player, if it didn't move (spec 32): no foreign key removes
	// it with the student.
	if err := q.DeleteStudentArena(ctx, from); err != nil {
		return fmt.Errorf("merge %d: %w", from, err)
	}
	// Their library rows (copied above when the other is a student) go: no
	// foreign key removes them with the student.
	if err := q.DeleteStudentLibrary(ctx, from); err != nil {
		return fmt.Errorf("merge %d: %w", from, err)
	}
	n, err := q.DeleteSelfStudent(ctx, from)
	if err != nil {
		return fmt.Errorf("merge %d: remove: %w", from, err)
	}
	if n != 1 {
		return fmt.Errorf("merge %d: not a registered student", from)
	}
	return nil
}

// SetNames sets the names a person chose for themselves; the sync never
// changes them, and the person sees them instead of HolliHop's. nil clears
// one (back to HolliHop's). Names are stored as given: the caller checks them.
func (d *Directory) SetNames(ctx context.Context, kind string, id int32, firstName, lastName *string) error {
	first, last := text(firstName), text(lastName)
	var n int64
	var err error
	switch kind {
	case KindStudent:
		n, err = d.q.SetStudentNames(ctx, peopledb.SetStudentNamesParams{FirstName: first, LastName: last, ClientID: id})
	case KindTeacher:
		n, err = d.q.SetTeacherNames(ctx, peopledb.SetTeacherNamesParams{FirstName: first, LastName: last, ID: id})
		if err == nil && n == 0 && id <= lastOfficeID { // joined to their card while this waited
			if id, err = d.q.JoinedInto(ctx, strconv.Itoa(int(id))); err != nil {
				return notFound(err)
			}
			n, err = d.q.SetTeacherNames(ctx, peopledb.SetTeacherNamesParams{FirstName: first, LastName: last, ID: id})
		}
	default:
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("set names: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetName is SetNames for one of the two (first, or else the last name); the
// other stays as it is.
func (d *Directory) SetName(ctx context.Context, kind string, id int32, first bool, name *string) error {
	var n int64
	var err error
	switch kind {
	case KindStudent:
		n, err = d.q.SetStudentName(ctx, peopledb.SetStudentNameParams{First: first, Name: text(name), ClientID: id})
	case KindTeacher:
		var p Person
		if p, err = d.Get(ctx, kind, id); err == nil { // the card's, for an account joined to it
			n, err = d.q.SetTeacherName(ctx, peopledb.SetTeacherNameParams{First: first, Name: text(name), ID: p.ID})
		}
	}
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// AcceptName is SetName for a name the office accepted (spec 45.2). A web
// account that chose no names of its own gets it as the name it signed up
// with, which HolliHop's replaces when the person enrols.
func (d *Directory) AcceptName(ctx context.Context, kind string, id int32, first bool, name string) error {
	if kind == KindStudent {
		n, err := d.q.SetSelfName(ctx, peopledb.SetSelfNameParams{First: first, Name: name, ClientID: id})
		if err != nil || n > 0 {
			return err
		}
	}
	return d.SetName(ctx, kind, id, first, &name)
}

func text(s *string) pgtype.Text {
	if s == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: *s, Valid: true}
}

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// GroupInfo is a group as shown to its students and teachers.
type GroupInfo struct {
	ID         int32  `json:"id"`
	Name       string `json:"name"`
	Discipline string `json:"discipline"`
	// Level is HolliHop's group level; roadmaps fall back to it when the
	// discipline names no level (spec 22.2, D38). Not in /v1/me.
	Level        string `json:"-"`
	LearningType string `json:"learning_type"`
	Office       string `json:"office"`
	Schedule     []Slot `json:"schedule"`
	// Teachers are those of the schedule, each once, with their pictures:
	// only where AddTeachers was asked for (/v1/me of a student).
	Teachers []GroupTeacher `json:"teachers,omitempty"`

	teachers []GroupTeacher // the schedule's, without pictures
}

// GroupTeacher is a teacher of a group as its students see them.
type GroupTeacher struct {
	ID   int32  `json:"id"`
	Name string `json:"name"`
	// PhotoURL is the photo they chose, else the school's portrait; null
	// with neither.
	PhotoURL *string `json:"photo_url"`
}

// Slot is a recurring lesson time of a group.
type Slot struct {
	Weekdays  []string `json:"weekdays"`   // "mon" … "sun"
	BeginTime string   `json:"begin_time"` // "14:00", school time
	EndTime   string   `json:"end_time"`
	Classroom string   `json:"classroom"`
	BeginDate string   `json:"begin_date,omitempty"` // "2026-09-01"; absent = open-ended
	EndDate   string   `json:"end_date,omitempty"`
	Teachers  []string `json:"teachers"`
}

// Groups returns the current and upcoming groups of a student (enrollments)
// or teacher (schedule items), with their schedules.
func (d *Directory) Groups(ctx context.Context, kind string, id int32, today time.Time) ([]GroupInfo, error) {
	day := pgtype.Date{Time: today, Valid: true}
	var groups []GroupInfo
	switch kind {
	case KindStudent:
		rows, err := d.q.StudentGroups(ctx, peopledb.StudentGroupsParams{ClientID: id, Today: day})
		if err != nil {
			return nil, fmt.Errorf("student groups: %w", err)
		}
		for _, r := range rows {
			groups = append(groups, GroupInfo{ID: r.ID, Name: r.Name, Discipline: r.Discipline, Level: r.Level, LearningType: r.LearningType, Office: r.Office})
		}
	case KindTeacher:
		rows, err := d.q.TeacherGroups(ctx, peopledb.TeacherGroupsParams{TeacherID: id, Today: day})
		if err != nil {
			return nil, fmt.Errorf("teacher groups: %w", err)
		}
		for _, r := range rows {
			groups = append(groups, GroupInfo{ID: r.ID, Name: r.Name, Discipline: r.Discipline, Level: r.Level, LearningType: r.LearningType, Office: r.Office})
		}
	default:
		return nil, ErrNotFound
	}
	if len(groups) == 0 {
		return []GroupInfo{}, nil
	}

	ids := make([]int32, len(groups))
	index := make(map[int32]int, len(groups))
	for i, g := range groups {
		ids[i], index[g.ID] = g.ID, i
		groups[i].Schedule = []Slot{}
	}
	items, err := d.q.GroupSchedules(ctx, peopledb.GroupSchedulesParams{GroupIds: ids, Today: day})
	if err != nil {
		return nil, fmt.Errorf("group schedules: %w", err)
	}

	var teacherIDs []int32
	for _, it := range items {
		teacherIDs = append(teacherIDs, it.TeacherIds...)
	}
	names := map[int32]string{}
	if len(teacherIDs) > 0 {
		rows, err := d.q.TeacherNames(ctx, teacherIDs)
		if err != nil {
			return nil, fmt.Errorf("teacher names: %w", err)
		}
		for _, r := range rows {
			names[r.ID] = strings.TrimSpace(r.FirstName + " " + r.LastName)
		}
	}

	for _, it := range items {
		slot := Slot{
			Weekdays:  WeekdayNames(it.Weekdays),
			BeginTime: clock(it.BeginTime),
			EndTime:   clock(it.EndTime),
			Classroom: it.Classroom,
			BeginDate: dateString(it.BeginDate),
			EndDate:   dateString(it.EndDate),
			Teachers:  []string{},
		}
		for _, tid := range it.TeacherIds {
			if n, ok := names[tid]; ok {
				slot.Teachers = append(slot.Teachers, n)
			}
		}
		g := &groups[index[it.GroupID]]
		g.Schedule = append(g.Schedule, slot)
		for _, tid := range it.TeacherIds {
			if n, ok := names[tid]; ok && !slices.ContainsFunc(g.teachers, func(t GroupTeacher) bool { return t.ID == tid }) {
				g.teachers = append(g.teachers, GroupTeacher{ID: tid, Name: n})
			}
		}
	}
	return groups, nil
}

// AddTeachers fills the groups' Teachers, with the pictures students see.
// Parents see only the school's portraits (spec 12.7), so their groups go
// without.
func (d *Directory) AddTeachers(ctx context.Context, groups []GroupInfo) error {
	var ids []int32
	for _, g := range groups {
		for _, t := range g.teachers {
			ids = append(ids, t.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := d.q.TeacherFaces(ctx, ids)
	if err != nil {
		return fmt.Errorf("teacher faces: %w", err)
	}
	faces := map[int32]string{}
	for _, r := range rows {
		faces[r.ID] = r.PhotoID
	}
	for i := range groups {
		groups[i].Teachers = slices.Clone(groups[i].teachers)
		for j := range groups[i].Teachers {
			if id := faces[groups[i].Teachers[j].ID]; id != "" {
				u := "/v1/photos/" + id
				groups[i].Teachers[j].PhotoURL = &u
			}
		}
	}
	return nil
}

var weekdayNames = [...]string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

// WeekdayNames decodes HolliHop's weekday bit set (Mon=1 … Sun=64).
func WeekdayNames(mask int16) []string {
	out := []string{}
	for i, name := range weekdayNames {
		if mask&(1<<i) != 0 {
			out = append(out, name)
		}
	}
	return out
}

func clock(t pgtype.Time) string {
	m := t.Microseconds / 60_000_000
	return fmt.Sprintf("%02d:%02d", m/60, m%60)
}

func dateString(d pgtype.Date) string {
	if !d.Valid {
		return ""
	}
	return d.Time.Format(time.DateOnly)
}

// OpenIssue is an open data-quality problem, as the admin panel lists it: a
// person who can't sign in until an admin fixes their phone in HolliHop.
type OpenIssue struct {
	ID         int64     `json:"id"`
	PersonKind string    `json:"person_kind"` // student or teacher
	PersonID   int32     `json:"person_id"`   // HolliHop client id or teacher id
	FirstName  string    `json:"first_name"`
	LastName   string    `json:"last_name"`
	Phone      string    `json:"phone"` // as typed in HolliHop
	Kind       string    `json:"kind"`  // phone_missing, phone_invalid, phone_duplicate
	Detail     string    `json:"detail"`
	Since      time.Time `json:"since"`
}

// OpenIssues lists open data-quality issues in the given branches.
func (d *Directory) OpenIssues(ctx context.Context, offices scope.Offices) ([]OpenIssue, error) {
	rows, err := d.q.OpenIssues(ctx, peopledb.OpenIssuesParams{AllOffices: offices.All, OfficeIds: offices.List()})
	if err != nil {
		return nil, fmt.Errorf("open issues: %w", err)
	}
	out := make([]OpenIssue, 0, len(rows))
	for _, r := range rows {
		out = append(out, OpenIssue{
			ID: r.ID, PersonKind: r.PersonKind, PersonID: r.PersonID, FirstName: r.FirstName, LastName: r.LastName,
			Phone: r.PhoneRaw, Kind: r.Kind, Detail: r.Detail, Since: r.FirstSeenAt.Time,
		})
	}
	return out, nil
}

// SystemNumbers counts the parents' numbers of the given branches' students
// by whether HolliHop lets the system write to them (spec 12.5).
func (d *Directory) SystemNumbers(ctx context.Context, offices scope.Offices) (SystemNumbers, error) {
	n, err := d.q.SystemNumberCounts(ctx, peopledb.SystemNumberCountsParams{AllOffices: offices.All, OfficeIds: offices.List()})
	if err != nil {
		return SystemNumbers{}, fmt.Errorf("count parents' numbers: %w", err)
	}
	return SystemNumbers{int(n.Allowed), int(n.NotAllowed), int(n.NotSaid)}, nil
}

// SelfStudentByPhone is the registered (self-made) account that logs in with
// phone (E.164); ErrNotFound if none.
func (d *Directory) SelfStudentByPhone(ctx context.Context, phone string) (int32, error) {
	id, err := d.q.SelfStudentByPhone(ctx, pgtype.Text{String: phone, Valid: true})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

// SettleSelfAccountConflict finishes an admin's merge of a web account into
// a HolliHop person (inside the merge's transaction): the number, freed by
// the merge, logs that person in at once rather than at the next sync, and
// their issue is resolved.
func SettleSelfAccountConflict(ctx context.Context, db peopledb.DBTX, kind string, id int32, phone string) error {
	q := peopledb.New(db)
	var err error
	if kind == KindStudent {
		err = q.SetStudentLoginPhones(ctx, peopledb.SetStudentLoginPhonesParams{Ids: []int32{id}, Phones: []string{phone}})
	} else {
		err = q.SetTeacherLoginPhones(ctx, peopledb.SetTeacherLoginPhonesParams{Ids: []int32{id}, Phones: []string{phone}})
	}
	if err != nil {
		return fmt.Errorf("give login phone: %w", err)
	}
	return q.ResolveIssue(ctx, peopledb.ResolveIssueParams{PersonKind: kind, PersonID: id, Kind: IssueSelfAccount})
}

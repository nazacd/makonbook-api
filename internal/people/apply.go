package people

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/people/peopledb"
)

// Result summarises what Apply changed. The sync uses the before/deactivated
// counts for its mass-change guard and stores the rest as run statistics.
type Result struct {
	Groups        int `json:"groups"`
	GroupsRemoved int `json:"groups_removed"`
	ScheduleItems int `json:"schedule_items"`
	Enrollments   int `json:"enrollments"`

	ActiveTeachersBefore int     `json:"active_teachers_before"`
	ActiveTeachers       int     `json:"active_teachers"`
	DeactivatedTeachers  []int32 `json:"deactivated_teachers"`
	ReactivatedTeachers  []int32 `json:"reactivated_teachers"`

	ActiveStudentsBefore int     `json:"active_students_before"`
	ActiveStudents       int     `json:"active_students"`
	StudentsReceived     int     `json:"students_received"`
	StudentsMissing      int     `json:"students_missing"`
	DeactivatedStudents  []int32 `json:"deactivated_students"`
	ReactivatedStudents  []int32 `json:"reactivated_students"`

	LoginPhones int `json:"login_phones"`
	// ParentPhones: the valid parents' numbers kept of the students read in
	// this run; ParentPhonesDropped those that weren't valid mobile numbers.
	ParentPhones        int `json:"parent_phones"`
	ParentPhonesDropped int `json:"parent_phones_dropped"`
	// ParentsNotSent: students HolliHop sent without the contact persons
	// field; ParentPhonesKept: set when the run would have dropped too many
	// of the stored numbers, so it dropped none.
	ParentsNotSent   int          `json:"parents_not_sent,omitempty"`
	ParentPhonesKept *ParentsKept `json:"parent_phones_kept,omitempty"`
	// ParentPhonesSystem: what HolliHop says of system messages to all the
	// stored numbers of active students' parents, after this run.
	ParentPhonesSystem *SystemNumbers `json:"parent_phones_system,omitempty"`
	Issues             map[string]int `json:"issues"` // open issues by kind
	IssuesResolved     int            `json:"issues_resolved"`

	// Linked are self-registered accounts that became HolliHop students in
	// this run (spec 21). The caller moves what other features keep under
	// the old id without a foreign key (auth.MoveStudent).
	Linked []Link `json:"linked,omitempty"`

	// JoinedTeachers are the office's support teachers' accounts that became
	// HolliHop teachers in this run (spec 36.6); JoinsFailed those that
	// should have and couldn't.
	JoinedTeachers []Join        `json:"joined_teachers,omitempty"`
	JoinsFailed    []JoinFailure `json:"joins_failed,omitempty"`
}

// SystemNumbers counts parents' numbers (each once) by HolliHop's
// UseMobileBySystem, "the system may write to this mobile": Allowed, not
// allowed (on any of their students), and not said (a number of the contact
// person's Phone field has no such mark). Every one of them is written to:
// the counts are for deciding whether to heed the mark (spec 12.5).
type SystemNumbers struct {
	Allowed    int `json:"allowed"`
	NotAllowed int `json:"not_allowed"`
	NotSaid    int `json:"not_said"`
}

// ParentsKept says why a run dropped no parents' number: of the Stored ones
// it would have dropped WouldDrop, after DroppedLastDay by the runs of the
// last 24 hours. What it added and changed went in.
type ParentsKept struct {
	Stored         int `json:"stored"`
	WouldDrop      int `json:"would_drop"`
	DroppedLastDay int `json:"dropped_last_day"`
}

// Link is a self-registered student re-keyed to their HolliHop ClientId.
type Link struct {
	SelfID   int32 `json:"self_id"`
	ClientID int32 `json:"client_id"`
}

// Apply writes a HolliHop snapshot inside tx. It must run in a transaction:
// schedule items and enrollments are deleted and re-inserted, and readers
// must never see the gap.
//
// Ownership rules (spec 6.2): only HolliHop-sourced columns are written;
// people who leave are deactivated, never deleted.
func Apply(ctx context.Context, tx pgx.Tx, s Snapshot) (Result, error) {
	q := peopledb.New(tx)
	var res Result

	if err := LockPhones(ctx, tx); err != nil {
		return res, fmt.Errorf("lock the numbers: %w", err)
	}
	before, err := q.CountActiveTeachers(ctx)
	if err != nil {
		return res, fmt.Errorf("count active teachers: %w", err)
	}
	res.ActiveTeachersBefore = int(before)
	before, err = q.CountActiveStudents(ctx)
	if err != nil {
		return res, fmt.Errorf("count active students: %w", err)
	}
	res.ActiveStudentsBefore = int(before)

	if err := applyGroups(ctx, q, s, &res); err != nil {
		return res, err
	}
	if err := applyTeachers(ctx, q, s, &res); err != nil {
		return res, err
	}
	studentIDs, fresh, err := applyStudents(ctx, q, s, &res)
	if err != nil {
		return res, err
	}
	plan, err := planLoginPhones(ctx, q)
	if err != nil {
		return res, err
	}
	if err := linkSelfAccounts(ctx, q, plan, fresh, &res); err != nil {
		return res, err
	}
	if err := joinOfficeAccounts(ctx, tx, q, &plan, s, &res); err != nil {
		return res, err
	}
	if err := applyParents(ctx, q, s, &res); err != nil {
		return res, err
	}
	parentIssues, err := parentPhoneIssues(ctx, q)
	if err != nil {
		return res, err
	}
	plan.issues = append(plan.issues, parentIssues...)
	if err := applyEnrollments(ctx, q, s, studentIDs, &res); err != nil {
		return res, err
	}
	if err := applyLoginPhones(ctx, q, plan, &res); err != nil {
		return res, err
	}
	n, err := q.SystemNumberCounts(ctx, peopledb.SystemNumberCountsParams{AllOffices: true, OfficeIds: []int32{}})
	if err != nil {
		return res, fmt.Errorf("count parents' numbers: %w", err)
	}
	res.ParentPhonesSystem = &SystemNumbers{int(n.Allowed), int(n.NotAllowed), int(n.NotSaid)}
	return res, nil
}

func applyGroups(ctx context.Context, q *peopledb.Queries, s Snapshot, res *Result) error {
	offices := make([]peopledb.UpsertOfficesParams, 0, len(s.Offices))
	for _, o := range s.Offices {
		offices = append(offices, peopledb.UpsertOfficesParams{ID: o.ID, Name: o.Name, UtcOffset: o.UTCOffset})
	}
	if err := execBatch(len(offices), func() batchResults { return q.UpsertOffices(ctx, offices) }); err != nil {
		return fmt.Errorf("upsert offices: %w", err)
	}

	groups := make([]peopledb.UpsertGroupsParams, 0, len(s.Groups))
	ids := make([]int32, 0, len(s.Groups))
	var items []peopledb.InsertScheduleItemsParams
	for _, g := range s.Groups {
		groups = append(groups, peopledb.UpsertGroupsParams{
			ID:           g.ID,
			Name:         g.Name,
			Discipline:   g.Discipline,
			Level:        g.Level,
			LearningType: g.LearningType,
			OfficeID:     pgtype.Int4{Int32: g.OfficeID, Valid: g.OfficeID != 0},
		})
		ids = append(ids, g.ID)
		for _, it := range g.Schedule {
			items = append(items, peopledb.InsertScheduleItemsParams{
				ID:         it.ID,
				GroupID:    g.ID,
				BeginDate:  date(it.BeginDate),
				EndDate:    date(it.EndDate),
				BeginTime:  timeOfDay(it.BeginTime),
				EndTime:    timeOfDay(it.EndTime),
				Weekdays:   it.Weekdays,
				Classroom:  it.Classroom,
				TeacherIds: nonNil(it.TeacherIDs),
			})
		}
	}
	if err := execBatch(len(groups), func() batchResults { return q.UpsertGroups(ctx, groups) }); err != nil {
		return fmt.Errorf("upsert groups: %w", err)
	}
	removed, err := q.MarkGroupsRemoved(ctx, ids)
	if err != nil {
		return fmt.Errorf("mark removed groups: %w", err)
	}

	if err := q.DeleteScheduleItems(ctx); err != nil {
		return fmt.Errorf("delete schedule items: %w", err)
	}
	if _, err := q.InsertScheduleItems(ctx, items); err != nil {
		return fmt.Errorf("insert schedule items: %w", err)
	}

	res.Groups, res.GroupsRemoved, res.ScheduleItems = len(groups), int(removed), len(items)
	return nil
}

func applyTeachers(ctx context.Context, q *peopledb.Queries, s Snapshot, res *Result) error {
	active := ActiveTeacherIDs(s)
	// Someone whose account the office made stays a support teacher after
	// HolliHop had a card for them, also when the card has no lessons any
	// more or students don't find them: they go when they're fired there or
	// switched off in the panel.
	kept, err := q.JoinedSupportTeachers(ctx)
	if err != nil {
		return fmt.Errorf("support teachers joined: %w", err)
	}
	support := toSet(kept)
	for _, t := range s.Teachers {
		if support[t.ID] && !t.Fired {
			active[t.ID] = true
		}
	}

	existing, err := q.ListTeacherIDs(ctx)
	if err != nil {
		return fmt.Errorf("list teachers: %w", err)
	}
	known := toSet(existing)

	// Store active teachers and keep stored ones up to date; never store
	// someone who has never been active (data minimisation).
	var rows []peopledb.UpsertTeachersParams
	for _, t := range s.Teachers {
		if active[t.ID] || known[t.ID] {
			rows = append(rows, peopledb.UpsertTeachersParams{
				ID: t.ID, FirstName: t.FirstName, LastName: t.LastName, PhoneRaw: t.PhoneRaw, Fired: t.Fired,
			})
		}
	}
	if err := execBatch(len(rows), func() batchResults { return q.UpsertTeachers(ctx, rows) }); err != nil {
		return fmt.Errorf("upsert teachers: %w", err)
	}

	present := make([]int32, 0, len(s.Teachers))
	for _, t := range s.Teachers {
		present = append(present, t.ID)
	}
	if err := q.MarkTeachersMissing(ctx, present); err != nil {
		return fmt.Errorf("mark deleted teachers: %w", err)
	}

	activeIDs := keys(active)
	if res.DeactivatedTeachers, err = q.DeactivateTeachersExcept(ctx, activeIDs); err != nil {
		return fmt.Errorf("deactivate teachers: %w", err)
	}
	if res.ReactivatedTeachers, err = q.ReactivateTeachers(ctx, activeIDs); err != nil {
		return fmt.Errorf("reactivate teachers: %w", err)
	}
	n, err := q.CountActiveTeachers(ctx)
	res.ActiveTeachers = int(n)
	return err
}

// applyStudents returns the client ids of every stored student afterwards,
// and those stored for the first time in this run (fresh).
func applyStudents(ctx context.Context, q *peopledb.Queries, s Snapshot, res *Result) (stored, fresh map[int32]bool, err error) {
	existing, err := q.ListStudentClientIDs(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("list students: %w", err)
	}
	stored = toSet(existing)
	fresh = map[int32]bool{}

	var rows []peopledb.UpsertStudentsParams
	present := make([]int32, 0, len(s.Students))
	for _, st := range s.Students {
		present = append(present, st.ClientID)
		if st.StatusID != StatusStudying && !stored[st.ClientID] {
			continue // never stored, not studying: nothing to do
		}
		rows = append(rows, peopledb.UpsertStudentsParams{
			ClientID:    st.ClientID,
			HhStudentID: st.HHStudentID,
			FirstName:   st.FirstName,
			LastName:    st.LastName,
			PhoneRaw:    st.PhoneRaw,
			HhStatusID:  pgtype.Int4{Int32: st.StatusID, Valid: st.StatusID != 0},
			OfficeIds:   nonNil(st.OfficeIDs),
		})
		if !stored[st.ClientID] {
			fresh[st.ClientID] = true
		}
		stored[st.ClientID] = true
	}
	if err := execBatch(len(rows), func() batchResults { return q.UpsertStudents(ctx, rows) }); err != nil {
		return nil, nil, fmt.Errorf("upsert students: %w", err)
	}
	res.StudentsReceived = len(s.Students)

	if s.StudentsComplete {
		missing, err := q.MarkStudentsMissing(ctx, present)
		if err != nil {
			return nil, nil, fmt.Errorf("mark missing students: %w", err)
		}
		res.StudentsMissing = int(missing)
	}

	if res.DeactivatedStudents, err = q.DeactivateStudents(ctx, StatusStudying); err != nil {
		return nil, nil, fmt.Errorf("deactivate students: %w", err)
	}
	if res.ReactivatedStudents, err = q.ReactivateStudents(ctx, StatusStudying); err != nil {
		return nil, nil, fmt.Errorf("reactivate students: %w", err)
	}
	n, err := q.CountActiveStudents(ctx)
	res.ActiveStudents = int(n)
	return stored, fresh, err
}

// loginPlan is who may log in with which number, and the issues of those
// who may not (PlanLoginPhones over the active people after this run).
type loginPlan struct {
	login   map[PersonKey]string
	issues  []Issue
	holders map[string][]phoneHolder // who in HolliHop has each number
}

// phoneHolder is an active HolliHop person with their names apart.
type phoneHolder struct {
	PersonKey
	FirstName, LastName string
}

func planLoginPhones(ctx context.Context, q *peopledb.Queries) (loginPlan, error) {
	rows, err := q.ListActivePhones(ctx)
	if err != nil {
		return loginPlan{}, fmt.Errorf("list phones: %w", err)
	}
	people := make([]PersonPhone, 0, len(rows))
	for _, r := range rows {
		people = append(people, PersonPhone{Kind: r.PersonKind, ID: r.PersonID, PhoneRaw: r.PhoneRaw, Name: r.LastName + " " + r.FirstName})
	}
	login, issues := PlanLoginPhones(people)
	holders := map[string][]phoneHolder{}
	for _, r := range rows {
		if e164, ok := NormalizePhone(r.PhoneRaw); ok {
			holders[e164] = append(holders[e164], phoneHolder{PersonKey{r.PersonKind, r.PersonID}, r.FirstName, r.LastName})
		}
	}
	return loginPlan{login: login, issues: issues, holders: holders}, nil
}

// linkSelfAccounts handles enrolment (spec 21): a student stored for the first
// time in this run (fresh) whose login phone is a self-registered account's
// is that person. Instead of keeping a second account, the self-registered row
// takes the HolliHop ClientId and data (foreign keys cascade), keeping its
// password, username, sessions and name overrides. Only fresh students are
// linked: one already stored has a history of their own, and merging two
// accounts is left to people (applyLoginPhones reports it).
func linkSelfAccounts(ctx context.Context, q *peopledb.Queries, plan loginPlan, fresh map[int32]bool, res *Result) error {
	if len(fresh) == 0 {
		return nil
	}
	self, err := q.SelfStudentPhones(ctx)
	if err != nil {
		return fmt.Errorf("self-registered phones: %w", err)
	}
	if len(self) == 0 {
		return nil
	}
	byPhone := make(map[string]int32, len(self))
	for _, r := range self {
		byPhone[r.LoginPhone] = r.ClientID
	}
	var links []Link
	for k, phone := range plan.login {
		if selfID, ok := byPhone[phone]; ok && k.Kind == KindStudent && fresh[k.ID] {
			links = append(links, Link{SelfID: selfID, ClientID: k.ID})
		}
	}
	sort.Slice(links, func(i, j int) bool { return links[i].ClientID < links[j].ClientID })
	for _, l := range links {
		hh, err := q.DeleteNewStudent(ctx, l.ClientID)
		if err != nil {
			return fmt.Errorf("link %d: remove the new row: %w", l.ClientID, err)
		}
		n, err := q.RekeySelfStudent(ctx, peopledb.RekeySelfStudentParams{
			ClientID: l.ClientID, HhStudentID: hh.HhStudentID, FirstName: hh.FirstName, LastName: hh.LastName,
			PhoneRaw: hh.PhoneRaw, HhStatusID: hh.HhStatusID, OfficeIds: hh.OfficeIds, SelfID: l.SelfID,
		})
		if err != nil {
			return fmt.Errorf("link %d to %d: %w", l.SelfID, l.ClientID, err)
		}
		if n != 1 {
			return fmt.Errorf("link %d to %d: self-registered row is gone", l.SelfID, l.ClientID)
		}
	}
	res.Linked = links
	return nil
}

// applyEnrollments replaces all enrollments with the current and future ones
// of stored students. HolliHop returns the whole history, and leaves
// enrollments of departed students open, so filtering here matters (spec 4.4).
// renewalGap: an enrollment that begins up to this many days after another of
// the same student in the same group ended renews it.
const renewalGap = 14

// SinceStart is the joined day of a student enrolled from the group's start.
var SinceStart = time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)

// joinedDays gives, for each enrollment (ended ones too), the day the student
// joined the group without a real break since: the first day of the overlapping
// and renewed enrollments it goes on from.
func joinedDays(all []Enrollment) []time.Time {
	type key struct{ group, student int32 }
	of := map[key][]int{}
	for i, e := range all {
		k := key{e.GroupID, e.StudentClientID}
		of[k] = append(of[k], i)
	}
	out := make([]time.Time, len(all))
	for _, list := range of {
		slices.SortStableFunc(list, func(a, b int) int { return all[a].BeginDate.Compare(all[b].BeginDate) })
		var joined, until time.Time // until: the last day so far; open: no end
		open := false
		for n, i := range list {
			e := all[i]
			if n == 0 || (!open && e.BeginDate.After(until.AddDate(0, 0, renewalGap+1))) {
				joined, until = e.BeginDate, e.EndDate
				if joined.IsZero() {
					joined = SinceStart
				}
			}
			if e.EndDate.IsZero() {
				open = true
			} else if e.EndDate.After(until) {
				until = e.EndDate
			}
			out[i] = joined
		}
	}
	return out
}

func applyEnrollments(ctx context.Context, q *peopledb.Queries, s Snapshot, students map[int32]bool, res *Result) error {
	groups := make(map[int32]bool, len(s.Groups))
	for _, g := range s.Groups {
		groups[g.ID] = true
	}

	joined := joinedDays(s.Enrollments)
	var rows []peopledb.InsertEnrollmentsParams
	for i, e := range s.Enrollments {
		if !e.EndDate.IsZero() && e.EndDate.Before(s.Today) {
			continue
		}
		if !students[e.StudentClientID] || !groups[e.GroupID] {
			continue
		}
		rows = append(rows, peopledb.InsertEnrollmentsParams{
			GroupID:         e.GroupID,
			StudentClientID: e.StudentClientID,
			BeginDate:       date(e.BeginDate),
			EndDate:         date(e.EndDate),
			Weekdays:        e.Weekdays,
			Joined:          date(joined[i]),
		})
	}

	if err := q.DeleteEnrollments(ctx); err != nil {
		return fmt.Errorf("delete enrollments: %w", err)
	}
	if _, err := q.InsertEnrollments(ctx, rows); err != nil {
		return fmt.Errorf("insert enrollments: %w", err)
	}
	res.Enrollments = len(rows)
	return nil
}

// applyLoginPhones sets the plan's login phones and records its issues. A
// number that is still a self-registered account's (after linkSelfAccounts)
// stays with that account: the HolliHop person gets an issue instead, since
// one number can't sign in two accounts.
func applyLoginPhones(ctx context.Context, q *peopledb.Queries, plan loginPlan, res *Result) error {
	login, issues := plan.login, plan.issues
	self, err := q.SelfStudentPhones(ctx)
	if err != nil {
		return fmt.Errorf("self-registered phones: %w", err)
	}
	if len(self) > 0 {
		byPhone := make(map[string]peopledb.SelfStudentPhonesRow, len(self))
		for _, r := range self {
			byPhone[r.LoginPhone] = r
		}
		for k, phone := range login {
			r, ok := byPhone[phone]
			if !ok {
				continue
			}
			delete(login, k)
			issues = append(issues, Issue{Person: k, Kind: IssueSelfAccount, Detail: fmt.Sprintf(
				"mobile %s is the number of a web account (%s %s, id %d) made before HolliHop had it; "+
					"if it is the same person, the IT moderator or a manager merges the accounts here, otherwise correct the number in HolliHop",
				phone, r.LastName, r.FirstName, r.ClientID)})
		}
		sortIssues(issues)
	}

	var studentIDs, teacherIDs []int32
	var studentPhones, teacherPhones []string
	for k, phone := range login {
		if k.Kind == KindStudent {
			studentIDs, studentPhones = append(studentIDs, k.ID), append(studentPhones, phone)
		} else {
			teacherIDs, teacherPhones = append(teacherIDs, k.ID), append(teacherPhones, phone)
		}
	}
	// Clear both tables before setting either, so a number moving between a
	// student and a teacher never exists twice.
	sp := peopledb.ClearStudentLoginPhonesParams{Ids: nonNil(studentIDs), Phones: nonNil(studentPhones)}
	tp := peopledb.ClearTeacherLoginPhonesParams{Ids: nonNil(teacherIDs), Phones: nonNil(teacherPhones)}
	if err := q.ClearStudentLoginPhones(ctx, sp); err != nil {
		return fmt.Errorf("clear student login phones: %w", err)
	}
	if err := q.ClearTeacherLoginPhones(ctx, tp); err != nil {
		return fmt.Errorf("clear teacher login phones: %w", err)
	}
	if err := q.SetStudentLoginPhones(ctx, peopledb.SetStudentLoginPhonesParams(sp)); err != nil {
		return fmt.Errorf("set student login phones: %w", err)
	}
	if err := q.SetTeacherLoginPhones(ctx, peopledb.SetTeacherLoginPhonesParams(tp)); err != nil {
		return fmt.Errorf("set teacher login phones: %w", err)
	}
	res.LoginPhones = len(login)

	upserts := make([]peopledb.UpsertIssuesParams, 0, len(issues))
	resolve := peopledb.ResolveIssuesExceptParams{PersonKinds: []string{}, PersonIds: []int32{}, Kinds: []string{}}
	res.Issues = map[string]int{}
	for _, is := range issues {
		upserts = append(upserts, peopledb.UpsertIssuesParams{
			PersonKind: is.Person.Kind, PersonID: is.Person.ID, Kind: is.Kind, Detail: is.Detail,
		})
		resolve.PersonKinds = append(resolve.PersonKinds, is.Person.Kind)
		resolve.PersonIds = append(resolve.PersonIds, is.Person.ID)
		resolve.Kinds = append(resolve.Kinds, is.Kind)
		res.Issues[is.Kind]++
	}
	resolved, err := q.ResolveIssuesExcept(ctx, resolve)
	if err != nil {
		return fmt.Errorf("resolve issues: %w", err)
	}
	res.IssuesResolved = int(resolved)
	if err := execBatch(len(upserts), func() batchResults { return q.UpsertIssues(ctx, upserts) }); err != nil {
		return fmt.Errorf("upsert issues: %w", err)
	}
	return nil
}

// The parents' guard: when a run would drop more than parentDropRatio of the
// stored numbers (and at least parentDropMin of them), counted with what the
// runs of the last 24 hours dropped, it drops none.
const (
	parentDropRatio = 0.20
	parentDropMin   = 10
)

// applyParents keeps the parents' numbers of every active student the run
// read (spec 12.5): each valid mobile number of their contact persons
// (Mobile, then Phone), in E.164, once, with who the person is; invalid ones
// are dropped and counted. A student the run didn't read (an incremental
// run's unchanged ones), or whose contact persons HolliHop didn't send,
// keeps what was kept, and their issue. A student sent twice counts once.
// The numbers of students who left go. A run that would drop many of the
// stored numbers, alone or after the last day's runs, drops none (a bad
// answer, not hundreds of parents without a phone), unless an admin allowed
// it: a student who would be left with fewer keeps the old ones beside the
// new; everyone else's go in as read.
func applyParents(ctx context.Context, q *peopledb.Queries, s Snapshot, res *Result) error {
	if _, err := q.ForgetInactiveParents(ctx); err != nil {
		return fmt.Errorf("forget the numbers of students who left: %w", err)
	}
	activeIDs, err := q.ActiveStudentIDs(ctx)
	if err != nil {
		return fmt.Errorf("active students: %w", err)
	}
	counts, err := q.ParentContactCounts(ctx)
	if err != nil {
		return fmt.Errorf("count parents' numbers: %w", err)
	}
	active, stored, before := toSet(activeIDs), map[int32]int{}, 0
	for _, c := range counts {
		stored[c.StudentClientID] = int(c.N)
		before += int(c.N)
	}

	var ids []int32
	var rows []peopledb.InsertParentContactsParams
	var reads []peopledb.UpsertParentReadsParams
	handled := map[int32]bool{}
	drop, dropped := 0, 0     // stored numbers that would go; invalid ones sent
	fewer := map[int32]bool{} // the students they would go from
	for _, st := range s.Students {
		if st.ParentsNotSent {
			res.ParentsNotSent++
			continue
		}
		if !active[st.ClientID] || handled[st.ClientID] {
			continue
		}
		handled[st.ClientID] = true
		ids = append(ids, st.ClientID)
		seen := map[string]bool{}
		numbers := 0
		for _, p := range st.Parents {
			for i, raw := range []string{p.Mobile, p.Phone} {
				if strings.TrimSpace(raw) == "" {
					continue
				}
				numbers++
				e164, ok := NormalizeMobile(raw)
				if !ok {
					dropped++
					continue
				}
				if seen[e164] {
					continue
				}
				seen[e164] = true
				row := peopledb.InsertParentContactsParams{StudentClientID: st.ClientID, Phone: e164,
					WhoIs: clip(strings.TrimSpace(p.WhoIs), 60), Position: int16(min(len(seen), 99))} //nolint:gosec // small
				if i == 0 && p.MobileBySystem != nil { // said of Mobile only
					row.UseBySystem = pgtype.Bool{Bool: *p.MobileBySystem, Valid: true}
				}
				rows = append(rows, row)
			}
		}
		if n := stored[st.ClientID] - len(seen); n > 0 {
			drop += n
			fewer[st.ClientID] = true
		}
		reads = append(reads, peopledb.UpsertParentReadsParams{StudentClientID: st.ClientID, Agents: int16(min(len(st.Parents), 99)), //nolint:gosec // small
			Numbers: int16(min(numbers, 99)), Valid: int16(min(len(seen), 99))}) //nolint:gosec // small
	}
	if len(ids) == 0 {
		return nil
	}
	if drop > 0 && !s.AllowMassChange {
		lately, err := q.ParentDropsLastDay(ctx)
		if err != nil {
			return fmt.Errorf("the parents' numbers dropped lately: %w", err)
		}
		if all := drop + int(lately); all >= parentDropMin && float64(all) > float64(before+int(lately))*parentDropRatio {
			res.ParentPhonesKept = &ParentsKept{Stored: before, WouldDrop: drop, DroppedLastDay: int(lately)}
			// Those students keep what is stored (and their issue); the
			// numbers read come in beside it.
			var students []int32
			var phones []string
			for _, r := range rows {
				if fewer[r.StudentClientID] {
					students, phones = append(students, r.StudentClientID), append(phones, r.Phone)
				}
			}
			if err := q.ClearParentPhones(ctx, peopledb.ClearParentPhonesParams{Students: nonNil(students), Phones: nonNil(phones)}); err != nil {
				return fmt.Errorf("clear parents' numbers: %w", err)
			}
			ids = slices.DeleteFunc(ids, func(id int32) bool { return fewer[id] })
			reads = slices.DeleteFunc(reads, func(r peopledb.UpsertParentReadsParams) bool { return fewer[r.StudentClientID] })
		} else if err := q.AddParentDrop(ctx, int32(drop)); err != nil { //nolint:gosec // small
			return fmt.Errorf("record the parents' numbers dropped: %w", err)
		}
	}
	if err := q.ClearParentContacts(ctx, ids); err != nil {
		return fmt.Errorf("clear parents' numbers: %w", err)
	}
	if len(rows) > 0 {
		if _, err := q.InsertParentContacts(ctx, rows); err != nil {
			return fmt.Errorf("parents' numbers: %w", err)
		}
	}
	if err := execBatch(len(reads), func() batchResults { return q.UpsertParentReads(ctx, reads) }); err != nil {
		return fmt.Errorf("parents read: %w", err)
	}
	res.ParentPhones, res.ParentPhonesDropped = len(rows), dropped
	return nil
}

// parentPhoneIssues are the active students HolliHop gives no valid parent's
// number, and those with a number that is on too many students (the admins'
// HolliHop issues).
func parentPhoneIssues(ctx context.Context, q *peopledb.Queries) ([]Issue, error) {
	rows, err := q.StudentsWithoutParentPhone(ctx)
	if err != nil {
		return nil, fmt.Errorf("students without a parent's number: %w", err)
	}
	out := make([]Issue, 0, len(rows))
	for _, r := range rows {
		detail := "no parent's number in HolliHop (contact persons: none)"
		switch {
		case r.Agents > 0 && r.Numbers == 0:
			detail = fmt.Sprintf("no parent's number in HolliHop (%d contact person(s), no number)", r.Agents)
		case r.Numbers > 0:
			detail = fmt.Sprintf("the parents' numbers in HolliHop aren't valid mobile numbers (%d)", r.Numbers)
		}
		out = append(out, Issue{Person: PersonKey{KindStudent, r.StudentClientID}, Kind: IssueParentPhone, Detail: detail})
	}
	shared, err := q.SharedParentPhones(ctx, ParentPhoneMax)
	if err != nil {
		return nil, fmt.Errorf("parents' numbers on many students: %w", err)
	}
	for _, r := range shared {
		text := fmt.Sprintf("the parent's number %s is on %d students", MaskPhone(r.Phone), r.Students)
		if n := len(out); n > 0 && out[n-1].Kind == IssueParentShared && out[n-1].Person.ID == r.StudentClientID {
			out[n-1].Detail += "; " + text // one issue a student
			continue
		}
		out = append(out, Issue{Person: PersonKey{KindStudent, r.StudentClientID}, Kind: IssueParentShared, Detail: text})
	}
	return out, nil
}

// clip cuts s to n runes.
func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

type batchResults interface {
	Exec(func(int, error))
	Close() error
}

// execBatch sends a batch (unless empty) and returns its first error.
func execBatch(n int, send func() batchResults) error {
	if n == 0 {
		return nil
	}
	br := send()
	var first error
	br.Exec(func(_ int, err error) {
		if err != nil && first == nil {
			first = err
		}
	})
	if err := br.Close(); err != nil && first == nil {
		first = err
	}
	return first
}

func date(t time.Time) pgtype.Date {
	return pgtype.Date{Time: t, Valid: !t.IsZero()}
}

func timeOfDay(d time.Duration) pgtype.Time {
	return pgtype.Time{Microseconds: d.Microseconds(), Valid: true}
}

func toSet(ids []int32) map[int32]bool {
	m := make(map[int32]bool, len(ids))
	for _, id := range ids {
		m[id] = true
	}
	return m
}

func keys(m map[int32]bool) []int32 {
	out := make([]int32, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// nonNil turns a nil slice into an empty one: pgx sends nil as SQL NULL,
// and "x = ANY(NULL)" or unnest(NULL) silently match nothing.
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

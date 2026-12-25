package admin

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/admin/admindb"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
)

// Role is what someone is in the admin panel (spec 13.1): one a person. A
// role is a fixed set of rights, which the API checks on every request; the
// panel only lays its pages out by them.
type Role string

const (
	RoleCEO       Role = "ceo"       // every right; the school's figures first
	RoleIT        Role = "it"        // every right; the whole panel open
	RoleManager   Role = "manager"   // the school's running, all branches
	RoleAdmin     Role = "admin"     // a branch's attendance, HolliHop, support, parents
	RoleMethodist Role = "methodist" // practice content and support teachers
	RoleExaminer  Role = "examiner"  // mid-term and final exams
)

// Roles in order, from the top.
var Roles = []Role{RoleCEO, RoleIT, RoleManager, RoleAdmin, RoleMethodist, RoleExaminer}

// Valid reports whether r is a role.
func (r Role) Valid() bool { return slices.Contains(Roles, r) }

// Top reports whether r is made on the server only (the CEO and the IT
// moderator): the panel never makes, changes or removes one.
func (r Role) Top() bool { return r == RoleCEO || r == RoleIT }

// Branched reports whether r is kept to branches; every other role sees all.
func (r Role) Branched() bool { return r == RoleAdmin }

// Right is something the panel lets someone see or do.
type Right string

const (
	RightSchool          Right = "school"           // the school's figures (spec 38)
	RightStaff           Right = "staff"            // the school's employees, their photos (spec 44)
	RightResults         Right = "results"          // SAT results: statistics, certificates
	RightResultsSettings Right = "results_settings" // thresholds, merges, the bot's senders, portraits
	RightActivity        Right = "activity"         // who uses the platform
	RightAttendance      Right = "attendance"       // lessons, marks, teacher corrections
	RightHolliHop        Right = "hollihop"         // HolliHop writes and data issues
	RightMergeAccounts   Right = "merge_accounts"   // fold a web account into a HolliHop person
	RightRating          Right = "rating"           // lesson calendars, missed ratings, the rules
	RightExams           Right = "exams"            // mid-term and final exams, term grades
	RightSupport         Right = "support"          // support teachers
	RightSupportLessons  Right = "support_lessons"  // support lessons
	RightSupportTopics   Right = "support_topics"   // support topics (school-wide)
	RightParents         Right = "parents"          // parents' reports and codes
	RightPractice        Right = "practice"         // practice tests, questions, competitions, exam variants
	RightReports         Right = "reports"          // students' issue reports on questions
	RightArena           Right = "arena"            // Arena moderation
	RightCourses         Right = "courses"          // the courses' flows and delays (spec 42.6)
	RightCourseReviews   Right = "course_reviews"   // reviewing and undoing large lesson changes (spec 42.6)
	RightHomework        Right = "homework"         // groups without homework, the reminders to teachers (spec 46.10)
	RightHomeworkCosts   Right = "homework_costs"   // what reading teachers' PDFs uses, and its limits (spec 46.10)
	RightAccess          Right = "access"           // who may use the panel
)

// AllRights in the panel's order.
var AllRights = []Right{
	RightSchool, RightStaff, RightResults, RightResultsSettings, RightActivity, RightAttendance, RightHolliHop, RightMergeAccounts,
	RightRating, RightExams, RightSupport, RightSupportLessons, RightSupportTopics, RightParents, RightPractice,
	RightReports, RightArena, RightCourses, RightCourseReviews, RightHomework, RightHomeworkCosts, RightAccess,
}

var roleRights = map[Role][]Right{
	RoleCEO: AllRights,
	RoleIT:  AllRights,
	// Everything but the exams (the examiners') and the Arena (the IT
	// moderator's).
	RoleManager: {
		RightSchool, RightStaff, RightResults, RightResultsSettings, RightActivity, RightAttendance, RightHolliHop, RightMergeAccounts,
		RightRating, RightSupport, RightSupportLessons, RightSupportTopics, RightParents, RightPractice, RightReports,
		RightCourses, RightCourseReviews, RightHomework, RightAccess,
	},
	RoleAdmin:     {RightAttendance, RightHolliHop, RightSupport, RightSupportLessons, RightParents, RightCourses, RightHomework},
	RoleMethodist: {RightPractice, RightReports, RightSupport, RightSupportTopics, RightCourseReviews},
	RoleExaminer:  {RightExams},
}

// Rights lists what r may see and do, in the panel's order.
func (r Role) Rights() []Right { return roleRights[r] }

// Has reports whether r has the right.
func (r Role) Has(right Right) bool { return slices.Contains(roleRights[r], right) }

// CanGrant reports whether someone of role r may give the role to another
// in the panel, or change or remove someone who has it. The CEO and the IT
// moderator give every role but their own two; a manager gives admins,
// methodists and examiners. Nobody else gives any.
func (r Role) CanGrant(role Role) bool {
	switch r {
	case RoleCEO, RoleIT:
		return role.Valid() && !role.Top()
	case RoleManager:
		return role == RoleAdmin || role == RoleMethodist || role == RoleExaminer
	}
	return false
}

// Grantable lists the roles r may give, from the top.
func (r Role) Grantable() []Role {
	out := []Role{}
	for _, role := range Roles {
		if r.CanGrant(role) {
			out = append(out, role)
		}
	}
	return out
}

// SupportRights is where a member has the support right now: nowhere when
// they are off the access list, or their role has no support right.
func SupportRights(ctx context.Context, db admindb.DBTX, memberType string, memberID int32) (scope.Offices, error) {
	a, err := admindb.New(db).GetAccess(ctx, admindb.GetAccessParams{MemberType: memberType, MemberID: memberID})
	if errors.Is(err, pgx.ErrNoRows) {
		return scope.Offices{}, nil
	}
	if err != nil {
		return scope.Offices{}, fmt.Errorf("access of %s %d: %w", memberType, memberID, err)
	}
	if p := principal(a); p.Has(RightSupport) {
		return p.Scope(), nil
	}
	return scope.Offices{}, nil
}

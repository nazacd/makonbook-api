package foundation

import (
	"slices"

	"github.com/nazacd/makonbook-api/internal/roadmap"
)

// The course model (spec 42.1): every course of the school (Foundation,
// Pre-SAT and Advanced, in Math and English) is a package of this format,
// imported, versioned and served the same way, side by side. A course is one
// per subject and level; its id in the API is "<subject>-<level>-v2" (the
// Foundation course's, live since 17 December 2026, is math-foundation-v2),
// and it replaces the old roadmap "<subject>-<level>" (spec 22) of the same
// subject and level while it is live.

// Subjects and Levels a course may have (the roadmaps' own, spec 22).
var (
	Subjects = []string{"math", "english"}
	Levels   = []string{"foundation", "pre-sat", "advanced"}
)

// CourseDef is a course of the registry.
type CourseDef struct {
	ID      string // the API's id: math-pre-sat-v2
	Subject string
	Level   string
	OldID   string // the old roadmap it replaces: math-pre-sat
}

// Course is the course of a subject and level.
func Course(subject, level string) (CourseDef, bool) {
	if !slices.Contains(Subjects, subject) || !slices.Contains(Levels, level) {
		return CourseDef{}, false
	}
	old := subject + "-" + level
	return CourseDef{ID: old + "-v2", Subject: subject, Level: level, OldID: old}, true
}

// CourseByID is the course with an API id ("math-foundation-v2").
func CourseByID(id string) (CourseDef, bool) {
	for _, s := range Subjects {
		for _, l := range Levels {
			if c, _ := Course(s, l); c.ID == id {
				return c, true
			}
		}
	}
	return CourseDef{}, false
}

// CourseByOldID is the course that replaces an old roadmap ("math-foundation").
func CourseByOldID(old string) (CourseDef, bool) {
	for _, s := range Subjects {
		for _, l := range Levels {
			if c, _ := Course(s, l); c.OldID == old {
				return c, true
			}
		}
	}
	return CourseDef{}, false
}

// GroupCourse is the course a group studies: its discipline and level read
// as the roadmaps read them (roadmap.GroupCourse, spec 22.2).
func GroupCourse(discipline, level string) (CourseDef, bool) {
	old, ok := roadmap.GroupCourse(discipline, level)
	if !ok {
		return CourseDef{}, false
	}
	return CourseByOldID(old)
}

// webBase is where the web shows a course: the Foundation course keeps its
// /foundation pages; every other course is /courses/<id>.
func webBase(course string) string {
	if course == CourseID {
		return "/foundation"
	}
	return "/courses/" + course
}

// courseOrder sorts courses math first, then by level.
func courseOrder(id string) int {
	c, ok := CourseByID(id)
	if !ok {
		return 100
	}
	return slices.Index(Subjects, c.Subject)*10 + slices.Index(Levels, c.Level)
}

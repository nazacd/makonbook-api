package satresults

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/nazacd/makonbook-api/internal/hollihop"
)

// HolliHop is what the results read from HolliHop: every student, group,
// teacher and enrollment, past ones included (the local mirror keeps only
// the current ones).
type HolliHop interface {
	GetTeachers(ctx context.Context) ([]hollihop.Teacher, error)
	GetEdUnits(ctx context.Context) ([]hollihop.EdUnit, error)
	GetStudents(ctx context.Context, updatedSince string) ([]hollihop.Student, string, error)
	GetEnrollmentHistory(ctx context.Context, clientID int32) ([]hollihop.EdUnitStudent, error)
}

// book is HolliHop as it was at one moment, ready for matching.
type book struct {
	at          time.Time
	dir         *Directory
	groups      *Groups
	students    map[int32]hollihop.Student
	teachers    map[int32]hollihop.Teacher
	enrollments map[int32][]hollihop.EdUnitStudent
}

// bookAge is how long a book is used before HolliHop is read again.
const bookAge = 6 * time.Hour

// library keeps the latest book and reads a new one when it is old.
type library struct {
	hh  HolliHop
	now func() time.Time
	mu  sync.Mutex
	cur *book
}

// get returns a book no older than bookAge (fresh: read now).
func (l *library) get(ctx context.Context, fresh bool) (*book, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cur != nil && !fresh && l.now().Sub(l.cur.at) < bookAge {
		return l.cur, nil
	}
	b, err := read(ctx, l.hh, l.now())
	if err != nil {
		if l.cur != nil && !fresh {
			return l.cur, nil // an old book beats none
		}
		return nil, err
	}
	l.cur = b
	return b, nil
}

func read(ctx context.Context, hh HolliHop, at time.Time) (*book, error) {
	teachers, err := hh.GetTeachers(ctx)
	if err != nil {
		return nil, err
	}
	units, err := hh.GetEdUnits(ctx)
	if err != nil {
		return nil, err
	}
	students, _, err := hh.GetStudents(ctx, "")
	if err != nil {
		return nil, err
	}
	enrollments, err := hh.GetEnrollmentHistory(ctx, 0)
	if err != nil {
		return nil, err
	}
	b := &book{
		at:          at,
		groups:      NewGroups(units),
		students:    make(map[int32]hollihop.Student, len(students)),
		teachers:    make(map[int32]hollihop.Teacher, len(teachers)),
		enrollments: map[int32][]hollihop.EdUnitStudent{},
	}
	people := make([]Person, 0, len(students))
	for _, s := range students {
		b.students[s.ClientID] = s
		people = append(people, Person{ID: s.ClientID, Name: studentName(s)})
	}
	b.dir = NewDirectory(people)
	for _, t := range teachers {
		b.teachers[t.ID] = t
	}
	for _, e := range enrollments {
		b.enrollments[e.StudentClientID] = append(b.enrollments[e.StudentClientID], e)
	}
	return b, nil
}

func studentName(s hollihop.Student) string {
	return strings.TrimSpace(strings.TrimSpace(s.FirstName) + " " + strings.TrimSpace(s.LastName))
}

// teacherName is a teacher as HolliHop names them, "" when unknown.
func (b *book) teacherName(id int32) string {
	t, ok := b.teachers[id]
	if !ok {
		return ""
	}
	return strings.TrimSpace(strings.TrimSpace(t.FirstName) + " " + strings.TrimSpace(t.LastName))
}

// candidates are the students whose names look like name, with their
// enrollments.
func (b *book) candidates(name string) []Candidate {
	found := b.dir.Find(name, 8, floor)
	out := make([]Candidate, len(found))
	for i, f := range found {
		out[i] = Candidate{Found: f, Enrollments: b.enrollments[f.ID]}
	}
	return out
}

package satresults

import (
	"context"
	"errors"
	"log/slog"
	"sort"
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

// ErrLoading: HolliHop is still being read, which takes a minute or two;
// the admin panel asks again shortly (spec 37.8).
var ErrLoading = errors.New("satresults: HolliHop is still being read")

const (
	// bookAge is how long a book is used before HolliHop is read again.
	bookAge = 6 * time.Hour
	// freshAge is how old a book asked for afresh may be: a read that
	// finished a moment ago is fresh.
	freshAge = 5 * time.Minute
	// readTimeout bounds one read of the whole of HolliHop.
	readTimeout = 10 * time.Minute
)

// library keeps the latest book. HolliHop is read in the background, one
// read at a time: the whole of it takes a minute or two, longer than a
// request may wait, so a request that stops waiting leaves the read going
// for the next one.
type library struct {
	hh   HolliHop
	now  func() time.Time
	mu   sync.Mutex
	cur  *book
	next *reading // the read under way, nil when none
}

// reading is a read of HolliHop under way; done is closed when it ends.
type reading struct {
	done chan struct{}
	b    *book
	err  error
}

type waitKey struct{}

// WaitAtMost makes calls with the returned context wait at most d for
// HolliHop to be read, then answer ErrLoading while the read goes on: for
// requests, which the server and the proxy cut off.
func WaitAtMost(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, waitKey{}, d)
}

// get returns a book no older than bookAge, or freshAge when fresh. Unless
// fresh, an old book is used while a new one is read.
func (l *library) get(ctx context.Context, fresh bool) (*book, error) {
	maxAge := bookAge
	if fresh {
		maxAge = freshAge
	}
	l.mu.Lock()
	cur := l.cur
	if cur != nil && l.now().Sub(cur.at) < maxAge {
		l.mu.Unlock()
		return cur, nil
	}
	r := l.start(ctx)
	l.mu.Unlock()
	if cur != nil && !fresh {
		return cur, nil
	}
	var limit <-chan time.Time
	if d, ok := ctx.Value(waitKey{}).(time.Duration); ok {
		t := time.NewTimer(d)
		defer t.Stop()
		limit = t.C
	}
	select {
	case <-r.done:
		return r.b, r.err
	case <-limit:
		return nil, ErrLoading
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// warm starts a read unless there is a book or one is under way.
func (l *library) warm(ctx context.Context) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cur == nil {
		l.start(ctx)
	}
}

// start begins a read unless one is under way; l.mu is held. The read keeps
// ctx's values but not its end.
func (l *library) start(ctx context.Context) *reading {
	if l.next != nil {
		return l.next
	}
	r := &reading{done: make(chan struct{})}
	l.next = r
	go func() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), readTimeout)
		defer cancel()
		began := time.Now()
		r.b, r.err = read(rctx, l.hh, l.now())
		if r.err != nil {
			slog.WarnContext(rctx, "SAT results: reading HolliHop failed", "error", r.err)
		} else {
			slog.InfoContext(rctx, "SAT results: HolliHop read", "students", len(r.b.students), "groups", len(r.b.groups.byID),
				"took", time.Since(began).Round(time.Second).String())
		}
		l.mu.Lock()
		if r.err == nil {
			l.cur = r.b
		}
		l.next = nil
		l.mu.Unlock()
		close(r.done)
	}()
	return r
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
// groupNames is the groups a student was in, the latest first, five at
// most: what Claude sees besides the names (spec 37.3).
func (b *book) groupNames(enrollments []hollihop.EdUnitStudent) []string {
	sorted := append([]hollihop.EdUnitStudent(nil), enrollments...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].BeginDate > sorted[j].BeginDate })
	var out []string
	for _, e := range sorted {
		if u, ok := b.groups.Group(e.EdUnitID); ok && len(out) < 5 {
			out = append(out, strings.TrimSpace(u.Name))
		}
	}
	return out
}

func (b *book) candidates(name string) []Candidate {
	found := b.dir.Find(name, 8, floor)
	out := make([]Candidate, len(found))
	for i, f := range found {
		out[i] = Candidate{Found: f, Enrollments: b.enrollments[f.ID]}
	}
	return out
}

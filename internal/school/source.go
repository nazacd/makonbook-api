// Package school is the school's own statistics for its leaders (spec 38):
// who studies now, who came, stayed and left, the teachers and their hours,
// branch by branch, this year against the last. Everything is read from
// HolliHop, which keeps the school's students, groups and lessons; nothing
// is stored.
package school

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/nazacd/makonbook-api/internal/hollihop"
)

// HolliHop is what the statistics read from HolliHop.
type HolliHop interface {
	GetTeachers(ctx context.Context) ([]hollihop.Teacher, error)
	GetEdUnits(ctx context.Context) ([]hollihop.EdUnit, error)
	GetStudents(ctx context.Context, updatedSince string) ([]hollihop.Student, string, error)
	GetEnrollmentHistory(ctx context.Context, clientID int32) ([]hollihop.EdUnitStudent, error)
	GetLessonDays(ctx context.Context, from, to string) ([]hollihop.EdUnitDays, error)
	GetLeads(ctx context.Context, createdFrom string) ([]hollihop.Lead, error)
	GetLeadStatuses(ctx context.Context) ([]hollihop.LeadStatus, error)
}

// ErrLoading: HolliHop is still being read, which takes a minute or two;
// the admin panel asks again shortly.
var ErrLoading = errors.New("school: HolliHop is still being read")

const (
	// snapAge is how long a reading is used before HolliHop is read again.
	// An older one is still answered while the next is read.
	snapAge = time.Hour
	// readTimeout bounds one read of the whole of HolliHop.
	readTimeout = 10 * time.Minute
	// yearsBack: lessons are read from 1 January this many years ago, so a
	// year can be set against the one before it.
	yearsBack = 2
)

// cache keeps the latest reading. HolliHop is read in the background, one
// read at a time: a request that stops waiting leaves the read going for
// the next one.
type cache struct {
	hh  HolliHop
	loc *time.Location
	now func() time.Time

	mu   sync.Mutex
	cur  *snapshot
	next *reading
}

type reading struct {
	done chan struct{}
	s    *snapshot
	err  error
}

type waitKey struct{}

// WaitAtMost makes calls with the returned context wait at most d for
// HolliHop to be read, then answer ErrLoading while the read goes on.
func WaitAtMost(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, waitKey{}, d)
}

// get returns the latest reading, starting a new one when it is older than
// snapAge; with none yet, it waits for the first.
func (c *cache) get(ctx context.Context) (*snapshot, error) {
	c.mu.Lock()
	cur := c.cur
	var r *reading
	if cur == nil || c.now().Sub(cur.at) >= snapAge {
		r = c.start(ctx)
	}
	c.mu.Unlock()
	if cur != nil {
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
		return r.s, r.err
	case <-limit:
		return nil, ErrLoading
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// warm starts a read unless there is a reading or one is under way.
func (c *cache) warm(ctx context.Context) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cur == nil {
		c.start(ctx)
	}
}

// start begins a read unless one is under way; c.mu is held. The read keeps
// ctx's values but not its end.
func (c *cache) start(ctx context.Context) *reading {
	if c.next != nil {
		return c.next
	}
	r := &reading{done: make(chan struct{})}
	c.next = r
	go func() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), readTimeout)
		defer cancel()
		began := time.Now()
		r.s, r.err = read(rctx, c.hh, c.now(), c.loc)
		if r.err != nil {
			slog.WarnContext(rctx, "school statistics: reading HolliHop failed", "error", r.err)
		} else {
			slog.InfoContext(rctx, "school statistics: HolliHop read", "students", len(r.s.students),
				"groups", len(r.s.units), "lesson days", len(r.s.days), "leads", len(r.s.leads),
				"took", time.Since(began).Round(time.Second).String())
		}
		c.mu.Lock()
		if r.err == nil {
			c.cur = r.s
		}
		c.next = nil
		c.mu.Unlock()
		close(r.done)
	}()
	return r
}

func read(ctx context.Context, hh HolliHop, at time.Time, loc *time.Location) (*snapshot, error) {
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
	today := dayOf(at.In(loc))
	from := today.yearStart(-yearsBack)
	// The whole of this month, lessons to come included: what is planned.
	to := today.monthEnd()
	days, err := hh.GetLessonDays(ctx, from.String(), to.String())
	if err != nil {
		return nil, err
	}
	s := build(at, today, teachers, units, students, enrollments, days)
	// The leads are a part of the page, not the whole of it: without them
	// (a key that can't read the CRM) the rest is still answered.
	statuses, err := hh.GetLeadStatuses(ctx)
	if err == nil {
		var leads []hollihop.Lead
		// A day early: createdFrom is UTC, and the school's 1 January
		// begins on the 31st there.
		if leads, err = hh.GetLeads(ctx, (from - 1).String()); err == nil {
			s.addLeads(leads, statuses, loc)
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		slog.WarnContext(ctx, "school statistics: reading HolliHop's leads failed", "error", err)
	}
	return s, nil
}

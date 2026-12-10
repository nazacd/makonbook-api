package school

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// trials knows, for the students who left after a trial lesson, whether
// they came to it at all (spec 38.3). A trial is a place in a group for a
// day; one who doesn't come is marked absent, and the trial moved to a later
// lesson. So a student who left after the trial and has no lesson day
// they weren't absent from never came. HolliHop answers this a student at a
// time, so it is read in the background after each reading, and a student
// is read again only once their card changes.
type trials struct {
	hh      HolliHop
	workers int

	mu    sync.Mutex
	marks map[int32]trialMark
	busy  bool
}

type trialMark struct {
	changed string // the card's Updated when read
	came    bool
}

const (
	// trialWorkers read students' days at once, well within HolliHop's
	// limit of 600 calls in 30 seconds.
	trialWorkers = 3
	// trialFailures stop a round: HolliHop is having trouble.
	trialFailures = 20
)

func newTrials(hh HolliHop) *trials {
	return &trials{hh: hh, workers: trialWorkers, marks: map[int32]trialMark{}}
}

// came is whether each trial leaver whose days were read came to a lesson.
func (t *trials) came(s *snapshot) map[int32]bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make(map[int32]bool, len(t.marks))
	for _, p := range s.students {
		if m, ok := t.marks[p.id]; ok && p.status == statusTrialLeft && m.changed == p.changed {
			out[p.id] = m.came
		}
	}
	return out
}

// check reads the days of the trial leavers since 1 January last year whose
// cards changed since they were read. One round at a time.
func (t *trials) check(ctx context.Context, s *snapshot) {
	t.mu.Lock()
	if t.busy {
		t.mu.Unlock()
		return
	}
	var todo []*student
	since := s.today.yearStart(-1)
	for _, p := range s.students {
		if p.status != statusTrialLeft || p.created < since {
			continue
		}
		if m, ok := t.marks[p.id]; !ok || m.changed != p.changed {
			todo = append(todo, p)
		}
	}
	if len(todo) == 0 {
		t.mu.Unlock()
		return
	}
	t.busy = true
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		t.busy = false
		t.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	began := time.Now()
	queue := make(chan *student)
	var wg sync.WaitGroup
	var failed, done int
	var fmu sync.Mutex
	for range t.workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range queue {
				came, err := t.cameTo(ctx, p, s.today)
				fmu.Lock()
				if err != nil {
					failed++
					if failed == 1 {
						slog.WarnContext(ctx, "school statistics: reading a trial's days failed", "error", err)
					}
					if failed >= trialFailures {
						cancel()
					}
					fmu.Unlock()
					continue
				}
				done++
				fmu.Unlock()
				t.mu.Lock()
				t.marks[p.id] = trialMark{changed: p.changed, came: came}
				t.mu.Unlock()
			}
		}()
	}
	for _, p := range todo {
		select {
		case queue <- p:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
	}
	close(queue)
	wg.Wait()
	slog.InfoContext(ctx, "school statistics: trial days read", "students", done, "failed", failed,
		"took", time.Since(began).Round(time.Second).String())
}

// cameTo is whether the student was at any lesson, from their first group's
// start (or their card) to today.
func (t *trials) cameTo(ctx context.Context, p *student, today day) (bool, error) {
	from := p.created
	if p.first > 0 && (from == 0 || p.first < from) {
		from = p.first
	}
	if from == 0 || from > today {
		from = today.yearStart(-1)
	}
	rows, err := t.hh.GetStudentDaysOf(ctx, p.id, from.String(), today.String())
	if err != nil {
		return false, err
	}
	for _, r := range rows {
		for _, d := range r.Days {
			if dd, ok := parseDay(d.Date); ok && dd <= today && !d.Pass {
				return true, nil
			}
		}
	}
	return false, nil
}

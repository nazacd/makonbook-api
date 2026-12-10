package school

import (
	"context"
	"time"
)

// Service answers the school statistics from HolliHop.
type Service struct {
	cache  *cache
	trials *trials
}

// NewService reads HolliHop with hh; loc is the school's time zone.
func NewService(hh HolliHop, loc *time.Location) *Service {
	t := newTrials(hh)
	return &Service{
		trials: t,
		cache: &cache{hh: hh, loc: loc, now: time.Now, after: func(ctx context.Context, s *snapshot) {
			t.check(ctx, s)
		}},
	}
}

// Warm starts reading HolliHop, so the page has figures when first opened.
func (s *Service) Warm(ctx context.Context) { s.cache.warm(ctx) }

// Stats is the statistics for a year (0: this one) and a branch (0: the
// whole school).
func (s *Service) Stats(ctx context.Context, year int, office int32) (Stats, error) {
	snap, err := s.cache.get(ctx)
	if err != nil {
		return Stats{}, err
	}
	if year == 0 {
		year = snap.today.time().Year()
	}
	ok := false
	for _, y := range snap.years() {
		ok = ok || y == year
	}
	if !ok {
		return Stats{}, &InputError{Message: "year is not one HolliHop has students for"}
	}
	return snap.stats(year, office, s.trials.came(snap)), nil
}

// InputError is a request the statistics can't answer.
type InputError struct{ Message string }

func (e *InputError) Error() string { return e.Message }

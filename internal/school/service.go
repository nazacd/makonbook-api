package school

import (
	"context"
	"errors"
	"time"

	"github.com/nazacd/makonbook-api/internal/places"
)

// Service answers the school statistics from HolliHop.
type Service struct {
	cache  *cache
	places *places.Service
}

// NewService reads HolliHop with hh; loc is the school's time zone; pl says
// where each office belongs (spec 38.5).
func NewService(hh HolliHop, loc *time.Location, pl *places.Service) *Service {
	return &Service{cache: &cache{hh: hh, loc: loc, now: time.Now}, places: pl}
}

// Warm starts reading HolliHop, so the page has figures when first opened.
func (s *Service) Warm(ctx context.Context) { s.cache.warm(ctx) }

// Offices are the offices of the latest reading of HolliHop, by id with
// their names (none before the first reading), for the places to place.
func (s *Service) Offices(context.Context) (map[int32]string, error) {
	s.cache.mu.Lock()
	cur := s.cache.cur
	s.cache.mu.Unlock()
	out := map[int32]string{}
	if cur != nil {
		for id, n := range cur.offices {
			out[id] = n
		}
	}
	return out, nil
}

// Stats is the statistics for a year (0: this one) and a place (zero: the
// whole school).
func (s *Service) Stats(ctx context.Context, year int, place places.Filter) (Stats, error) {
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
	pl, err := s.places.Load(ctx)
	if err != nil {
		return Stats{}, err
	}
	if place, err = pl.Normalize(place); err != nil {
		var bad *places.InputError
		if errors.As(err, &bad) {
			return Stats{}, &InputError{Message: bad.Message}
		}
		return Stats{}, err
	}
	return snap.stats(year, pl, place), nil
}

// InputError is a request the statistics can't answer.
type InputError struct{ Message string }

func (e *InputError) Error() string { return e.Message }

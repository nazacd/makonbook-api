package foundation

import (
	"context"
	"errors"
	"strings"

	"github.com/nazacd/makonbook-api/internal/roadmap"
	"github.com/nazacd/makonbook-api/internal/universities"
)

// Each stop's logo on the map (spec 41.3): the roadmaps' stop logos (spec
// 22.7, the files beside the curriculum) by the university's slug, else the
// universities' logos (spec 24) by id, name or short name; none, null.

// LogoSource gives logo URLs by slug (roadmap.Slug of a university's name).
type LogoSource func(ctx context.Context) (map[string]string, error)

// logoAliases are other slugs of the same university, where an older course
// named it otherwise ("KAIST (Korea Advanced Institute of Science and
// Technology)").
var logoAliases = map[string][]string{
	"kaist": {"kaist-korea-advanced-institute-of-science-and-technology"},
}

// logoKeys are the slugs a stop's university may have a logo under: its own,
// with or without a leading "the", and its aliases.
func logoKeys(university string) []string {
	slug := roadmap.Slug(university)
	if slug == "" {
		return nil
	}
	keys := []string{slug}
	if rest, ok := strings.CutPrefix(slug, "the-"); ok {
		keys = append(keys, rest)
	} else {
		keys = append(keys, "the-"+slug)
	}
	return append(keys, logoAliases[slug]...)
}

// findLogo is the first logo of university in the indexes, in their order.
func findLogo(indexes []map[string]string, university string) *string {
	keys := logoKeys(university)
	for _, idx := range indexes {
		for _, k := range keys {
			if u, ok := idx[k]; ok {
				return &u
			}
		}
	}
	return nil
}

// UniversityLogos is the universities' logos (spec 24) as a LogoSource:
// each under its id (the slug of its English name), the slug of its name and
// of its short name, the first university to claim a key keeping it.
func UniversityLogos(list func(context.Context) (universities.List, error)) LogoSource {
	return func(ctx context.Context) (map[string]string, error) {
		l, err := list(ctx)
		if err != nil {
			return nil, err
		}
		out := map[string]string{}
		for _, u := range l.Universities {
			if u.LogoURL == nil {
				continue
			}
			keys := []string{u.ID, roadmap.Slug(u.Name)}
			if u.ShortName != nil {
				keys = append(keys, roadmap.Slug(*u.ShortName))
			}
			for _, k := range keys {
				if _, taken := out[k]; k != "" && !taken {
					out[k] = *u.LogoURL
				}
			}
		}
		return out, nil
	}
}

// WithLogos gives the map's stops their logos from sources, in order.
func (s *Service) WithLogos(sources ...LogoSource) *Service {
	s.logos = sources
	return s
}

// logoIndexes asks every source once.
func (s *Service) logoIndexes(ctx context.Context) ([]map[string]string, error) {
	out := make([]map[string]string, 0, len(s.logos))
	for _, src := range s.logos {
		idx, err := src(ctx)
		if err != nil {
			return nil, err
		}
		out = append(out, idx)
	}
	return out, nil
}

// Universities are the live courses' stops, once each in order (math
// first, then by level); none before an import. `curriculum import` takes
// their logos too (spec 22.7).
func (s *Service) Universities(ctx context.Context) ([]string, error) {
	courses, err := s.LiveCourses(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	seen := map[string]bool{}
	for _, c := range courses {
		lc, err := s.live(ctx, c.ID)
		if errors.Is(err, ErrNoCourse) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, u := range lc.route.Units {
			if n := u.Stop.University; n != "" && !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	return out, nil
}

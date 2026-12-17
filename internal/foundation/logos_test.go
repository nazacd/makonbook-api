package foundation

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/nazacd/makonbook-api/internal/universities"
)

func TestLogoKeys(t *testing.T) {
	for name, want := range map[string][]string{
		"Example University":         {"example-university", "the-example-university"},
		"The University of Atlantis": {"the-university-of-atlantis", "university-of-atlantis"},
		"École du Lac":               {"ecole-du-lac", "the-ecole-du-lac"},
		"KAIST":                      {"kaist", "the-kaist", "kaist-korea-advanced-institute-of-science-and-technology"},
		"":                           nil,
		"  ":                         nil,
	} {
		if got := logoKeys(name); !slices.Equal(got, want) {
			t.Errorf("logoKeys(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestFindLogo(t *testing.T) {
	stops := map[string]string{"university-of-atlantis": "/v1/logos/university-of-atlantis?v=1", "example-university": "/v1/logos/example-university?v=2"}
	unis := map[string]string{"example-university": "/v1/universities/example-university/logo?v=3", "harbour-college": "/v1/universities/harbour-college/logo?v=4"}
	indexes := []map[string]string{stops, unis}
	for name, want := range map[string]string{
		"The University of Atlantis": stops["university-of-atlantis"], // the old courses' name had no "The"
		"Example University":         stops["example-university"],     // the stop logos come first
		"Harbour College":            unis["harbour-college"],         // else the universities'
		"Nowhere Institute":          "",
	} {
		got := findLogo(indexes, name)
		if (got == nil) != (want == "") || got != nil && *got != want {
			t.Errorf("findLogo(%q) = %v, want %q", name, got, want)
		}
	}
	if findLogo(nil, "Example University") != nil {
		t.Error("no sources, no logo")
	}
}

func TestUniversityLogos(t *testing.T) {
	url := func(s string) *string { return &s }
	short := "HC"
	list := universities.List{Universities: []universities.Summary{
		{ID: "harbour-college", Name: "Harbour College", ShortName: &short, LogoURL: url("/a")},
		{ID: "harbour-college-2", Name: "Harbour College", LogoURL: url("/b")}, // the same name: the first keeps it
		{ID: "plain-school", Name: "Plain School"},                             // no logo
		{ID: "lake-academy", Name: "Lake Académie", LogoURL: url("/c")},
	}}
	src := UniversityLogos(func(context.Context) (universities.List, error) { return list, nil })
	got, err := src(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"harbour-college": "/a", "hc": "/a", "harbour-college-2": "/b", "lake-academy": "/c", "lake-academie": "/c"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: got %q, want %q", k, got[k], v)
		}
	}
	boom := errors.New("down")
	if _, err := UniversityLogos(func(context.Context) (universities.List, error) { return universities.List{}, boom })(t.Context()); !errors.Is(err, boom) {
		t.Errorf("an error: %v", err)
	}
}

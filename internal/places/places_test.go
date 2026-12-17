package places

import (
	"testing"
)

func school() *Places {
	tashkent, bukhara := int32(1), int32(2)
	return New([]Region{{1, "Tashkent"}, {2, "Bukhara"}, {3, "Gulistan"}}, []Office{
		{ID: 3, Name: "Novza", Department: Offline, RegionID: &tashkent, Placed: true},
		{ID: 4, Name: "Minor", Department: Offline, RegionID: &tashkent, Placed: true},
		{ID: 5, Name: "Buxoro", Department: Offline, RegionID: &bukhara, Placed: true},
		{ID: 6, Name: "New one", Department: Offline},
		{ID: 7, Name: "Online", Department: Online, Placed: true},
		{ID: 1, Name: "Drujba", Department: Excluded, Placed: true},
	})
}

func TestMatch(t *testing.T) {
	p := school()
	for _, c := range []struct {
		name   string
		f      Filter
		office int32
		want   bool
	}{
		{"all, a branch", Filter{}, 3, true},
		{"all, online", Filter{}, 7, true},
		{"all, no office", Filter{}, 0, true},
		{"all, left out", Filter{}, 1, false},
		{"all, never placed", Filter{}, 99, true},
		{"online", Filter{Dept: Online}, 7, true},
		{"online, a branch", Filter{Dept: Online}, 3, false},
		{"online, no office", Filter{Dept: Online}, 0, false},
		{"offline, a branch", Filter{Dept: Offline}, 5, true},
		{"offline, one with no region", Filter{Dept: Offline}, 6, true},
		{"offline, online", Filter{Dept: Offline}, 7, false},
		{"offline, left out", Filter{Dept: Offline}, 1, false},
		{"Tashkent, Novza", Filter{Dept: Offline, Region: 1}, 3, true},
		{"Tashkent, Minor", Filter{Dept: Offline, Region: 1}, 4, true},
		{"Tashkent, Bukhara's", Filter{Dept: Offline, Region: 1}, 5, false},
		{"Tashkent, no region", Filter{Dept: Offline, Region: 1}, 6, false},
		{"Novza", Filter{Dept: Offline, Region: 1, Office: 3}, 3, true},
		{"Novza, Minor", Filter{Dept: Offline, Region: 1, Office: 3}, 4, false},
	} {
		if got := p.Match(c.f, c.office); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	// Nothing read yet: every office an offline one with no region.
	var none *Places
	if !none.Match(Filter{Dept: Offline}, 3) || none.Match(Filter{Dept: Online}, 3) || none.Dept(0) != "" {
		t.Error("no places")
	}
}

func TestNormalize(t *testing.T) {
	p := school()
	for _, c := range []struct {
		in, want Filter
	}{
		{Filter{}, Filter{}},
		{Filter{Dept: "all"}, Filter{}},
		{Filter{Office: 3}, Filter{Dept: Offline, Region: 1, Office: 3}},
		{Filter{Dept: Online, Office: 3}, Filter{Dept: Offline, Region: 1, Office: 3}},
		{Filter{Office: 7}, Filter{Dept: Online, Office: 7}},
		{Filter{Dept: Online, Region: 1}, Filter{Dept: Online}},
		{Filter{Region: 2}, Filter{Dept: Offline, Region: 2}},
		{Filter{Office: 99}, Filter{Dept: Offline, Office: 99}},
	} {
		got, err := p.Normalize(c.in)
		if err != nil || got != c.want {
			t.Errorf("%+v: %+v %v", c.in, got, err)
		}
	}
	for _, bad := range []Filter{{Dept: "elsewhere"}, {Office: 1}, {Region: 9}, {Office: -1}} {
		if _, err := p.Normalize(bad); err == nil {
			t.Errorf("%+v: no error", bad)
		}
	}
}

func TestOptions(t *testing.T) {
	p := school()
	all := p.Options(nil)
	if len(all.Online) != 1 || all.Online[0].ID != 7 || len(all.Regions) != 3 || len(all.Unplaced) != 1 || all.Unplaced[0].ID != 6 {
		t.Fatalf("options: %+v", all)
	}
	if r := all.Regions[0]; r.Name != "Tashkent" || len(r.Branches) != 2 || r.Branches[0].Name != "Minor" || r.Branches[1].Name != "Novza" {
		t.Errorf("Tashkent: %+v", r)
	}
	// Only the offices a page has figures for; the regions stay.
	seen := p.Options(map[int32]string{3: "NOVZA", 1: "DRUJBA", 7: ""})
	if len(seen.Online) != 1 || seen.Online[0].Name != "Online" || len(seen.Regions) != 3 || len(seen.Regions[0].Branches) != 1 ||
		seen.Regions[0].Branches[0].Name != "NOVZA" || len(seen.Unplaced) != 0 || len(seen.Regions[1].Branches) != 0 {
		t.Errorf("seen: %+v", seen)
	}
	if id, name := p.Online(); id != 7 || name != "Online" {
		t.Errorf("online: %d %s", id, name)
	}
}

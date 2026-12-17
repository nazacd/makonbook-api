package places

import (
	"context"
	"errors"
	"testing"

	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

// The Branches page: HolliHop's offices and those seen elsewhere, placed by
// a person; regions added, renamed and removed once empty.
func TestService(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO offices (id, name) VALUES (3, 'Novza'), (7, ' Online ')`); err != nil {
		t.Fatal(err)
	}
	s := NewService(pool)
	s.AddSource(func(context.Context) (map[int32]string, error) {
		return map[int32]string{9: "Old branch", 3: "NOVZA", 0: "none"}, nil
	})
	list, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Offices) != 3 || len(list.Regions) != 3 || list.Regions[0].Name != "Tashkent" {
		t.Fatalf("list: %+v", list)
	}
	for _, o := range list.Offices {
		if o.Placed || o.Department != Offline || (o.ID == 3 && o.Name != "Novza") || (o.ID == 7 && o.Name != "Online") || (o.ID == 9 && o.Name != "Old branch") {
			t.Errorf("not placed yet: %+v", o)
		}
	}
	tashkent := list.Regions[0].ID
	if list, err = s.PlaceOffice(ctx, 3, Offline, tashkent, "boss"); err != nil {
		t.Fatal(err)
	}
	if list, err = s.PlaceOffice(ctx, 7, Online, tashkent, "boss"); err != nil { // no region for the Online department
		t.Fatal(err)
	}
	if list, err = s.PlaceOffice(ctx, 9, Excluded, 0, "boss"); err != nil { // seen only on SAT credits
		t.Fatal(err)
	}
	if list.Regions[0].Branches != 1 || list.Offices[0].Name != "Novza" || !list.Offices[0].Placed || list.Offices[0].SetBy != "boss" {
		t.Errorf("placed: %+v", list)
	}
	p, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if p.Dept(7) != Online || p.Region(7) != 0 || p.Region(3) != tashkent || !p.Excluded(9) || p.Name(9) != "Old branch" {
		t.Errorf("loaded: %+v", p.offices)
	}
	for _, bad := range []struct {
		id     int32
		dept   string
		region int32
	}{{3, "elsewhere", 0}, {3, Offline, 999}, {42, Offline, 0}} {
		if _, err := s.PlaceOffice(ctx, bad.id, bad.dept, bad.region, "boss"); err == nil {
			t.Errorf("placed: %+v", bad)
		}
	}

	// Regions.
	if list, err = s.AddRegion(ctx, "  Samarkand  "); err != nil || list.Regions[3].Name != "Samarkand" {
		t.Fatalf("added: %+v %v", list.Regions, err)
	}
	if _, err := s.AddRegion(ctx, "Tashkent"); err == nil {
		t.Error("the same name twice")
	}
	samarkand := list.Regions[3].ID
	if list, err = s.RenameRegion(ctx, samarkand, "Samarqand"); err != nil || list.Regions[3].Name != "Samarqand" {
		t.Errorf("renamed: %+v %v", list.Regions, err)
	}
	if _, err := s.DeleteRegion(ctx, tashkent); err == nil {
		t.Error("removed a region with a branch")
	}
	if list, err = s.DeleteRegion(ctx, samarkand); err != nil || len(list.Regions) != 3 {
		t.Errorf("removed: %+v %v", list.Regions, err)
	}
	if _, err := s.DeleteRegion(ctx, samarkand); !errors.Is(err, ErrNotFound) {
		t.Errorf("removed twice: %v", err)
	}
}

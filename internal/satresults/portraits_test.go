package satresults

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"testing"

	"github.com/nazacd/makonbook-api/internal/platform/testdb"
	db "github.com/nazacd/makonbook-api/internal/satresults/satresultsdb"
)

func TestPortraits(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	s := NewService(pool, nil)
	// Sanjar works here; his old record was merged into this one; Ketgan
	// left with no results.
	if _, err := pool.Exec(ctx, `INSERT INTO teachers (id, first_name, last_name, phone_raw, fired)
		VALUES (10, 'Sanjar', 'Ustoz', '', false), (11, 'Sanjar', 'Ustozov', '', true), (12, 'Ketgan', 'Ustoz', '', true)`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO sat_teacher_merges (teacher_id, into_id, set_by) VALUES (11, 10, 'boss')`); err != nil {
		t.Fatal(err)
	}
	picture := func(side int) []byte {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, side, side))); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	photos := func() int {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM photos`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	list := func() []Portrait {
		t.Helper()
		got, err := s.Portraits(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	if _, err := s.SetPortrait(ctx, 10, []byte("not a picture")); !errors.Is(err, ErrInvalidPortrait) {
		t.Errorf("not a picture: %v", err)
	}
	if _, err := s.SetPortrait(ctx, 10, picture(4097)); !errors.Is(err, ErrPortraitTooLarge) && !errors.Is(err, ErrInvalidPortrait) {
		t.Errorf("over 4096 pixels: %v", err)
	}
	if _, err := s.SetPortrait(ctx, 99, picture(4)); !errors.Is(err, ErrNotFound) {
		t.Errorf("nobody: %v", err)
	}
	// The merged record gives it to the one it was merged into.
	if to, err := s.SetPortrait(ctx, 11, picture(4)); err != nil || to != 10 {
		t.Fatalf("merged: %d %v", to, err)
	}
	got := list()
	if len(got) != 1 || got[0].ID != 10 || got[0].PortraitURL == nil || got[0].Credited {
		t.Fatalf("portraits: %+v", got)
	}
	first := *got[0].PortraitURL
	// The board shows it, and the admin panel's photo route serves it.
	names, err := s.teacherNamesOf(ctx, []int32{10})
	if err != nil {
		t.Fatal(err)
	}
	if u := names.row(10, "").PhotoURL; u == nil || *u != first {
		t.Errorf("board photo: %v", u)
	}
	if _, err := db.New(pool).Photo(ctx, first[len("/v1/admin/sat/photos/"):]); err != nil {
		t.Errorf("served: %v", err)
	}
	// Replaced: a new URL, the old picture gone.
	if _, err := s.SetPortrait(ctx, 10, picture(5)); err != nil {
		t.Fatal(err)
	}
	if got := list(); *got[0].PortraitURL == first || photos() != 1 {
		t.Errorf("replaced: %v, %d photos", *got[0].PortraitURL, photos())
	}
	if err := s.RemovePortrait(ctx, 10); err != nil {
		t.Fatal(err)
	}
	if got := list(); got[0].PortraitURL != nil || photos() != 0 {
		t.Errorf("removed: %+v, %d photos", got[0], photos())
	}
}

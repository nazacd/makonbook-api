package people_test

import (
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

// A student's groups say who teaches them, with the picture students see:
// the teacher's own photo, else the school's portrait, else none. Groups
// alone (what a parent's calls use) never carry pictures.
func TestAddTeachers(t *testing.T) {
	pool := testdb.New(t)
	apply(t, pool, baseSnapshot())
	dir := people.NewDirectory(pool)
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	read := func(add bool) []people.GroupInfo {
		t.Helper()
		gs, err := dir.Groups(t.Context(), people.KindStudent, 1, time.Now())
		if err != nil || len(gs) == 0 {
			t.Fatalf("groups: %v %v", gs, err)
		}
		if add {
			if err := dir.AddTeachers(t.Context(), gs); err != nil {
				t.Fatal(err)
			}
		}
		return gs
	}
	if gs := read(false); gs[0].Teachers != nil {
		t.Errorf("teachers nobody asked for: %v", gs[0].Teachers)
	}
	gs := read(true)
	if len(gs[0].Teachers) != 1 || gs[0].Teachers[0].PhotoURL != nil || gs[0].Teachers[0].Name != gs[0].Schedule[0].Teachers[0] {
		t.Fatalf("without a photo: %+v", gs[0])
	}
	id := gs[0].Teachers[0].ID
	exec(`INSERT INTO photos (id, content_type, data) VALUES ('school', 'image/jpeg', '\x01'), ('own', 'image/jpeg', '\x02')`)
	if _, err := pool.Exec(t.Context(), `INSERT INTO teacher_portraits (teacher_id, photo_id) VALUES ($1, 'school')`, id); err != nil {
		t.Fatal(err)
	}
	if u := read(true)[0].Teachers[0].PhotoURL; u == nil || *u != "/v1/photos/school" {
		t.Errorf("the school's portrait: %v", u)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO credentials (person_kind, person_id, username, photo_id) VALUES ('teacher', $1, 'face.test', 'own')`, id); err != nil {
		t.Fatal(err)
	}
	if u := read(true)[0].Teachers[0].PhotoURL; u == nil || *u != "/v1/photos/own" {
		t.Errorf("their own photo goes first: %v", u)
	}
}

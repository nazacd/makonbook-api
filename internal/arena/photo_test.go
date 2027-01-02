package arena

import (
	"testing"

	"github.com/nazacd/makonbook-api/internal/people"
)

// A teacher's card shows the photo they chose, else the school's portrait.
func TestTeacherCardPhoto(t *testing.T) {
	w := newWorld(t)
	ctx := t.Context()
	do := func(sql string) {
		t.Helper()
		if _, err := w.pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	do(`INSERT INTO teachers (id, first_name, last_name, phone_raw, fired) VALUES (3, 'Sarvar', 'Karimov', '', false)`)
	p, err := w.e.Player(ctx, people.KindTeacher, 3)
	if err != nil {
		t.Fatal(err)
	}
	is := func(when, want string) {
		t.Helper()
		cards, err := w.e.cards(ctx, []int64{p.ID})
		if err != nil || cards[p.ID] == nil {
			t.Fatalf("%s: %v, %v", when, cards, err)
		}
		got := ""
		if u := cards[p.ID].PhotoURL; u != nil {
			got = *u
		}
		if got != want {
			t.Fatalf("%s: %q, want %q", when, got, want)
		}
	}
	is("nothing", "")
	do(`INSERT INTO photos (id, content_type, data) VALUES ('portrait', 'image/jpeg', '\x00'), ('own', 'image/jpeg', '\x00')`)
	do(`INSERT INTO teacher_portraits (teacher_id, photo_id) VALUES (3, 'portrait')`)
	is("the portrait alone", "/v1/photos/portrait")
	do(`INSERT INTO credentials (person_kind, person_id, photo_id) VALUES ('teacher', 3, 'own')
	    ON CONFLICT (person_kind, person_id) DO UPDATE SET photo_id = EXCLUDED.photo_id`)
	is("their own", "/v1/photos/own")
}

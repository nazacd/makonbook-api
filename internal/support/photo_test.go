package support

import (
	"testing"

	"github.com/nazacd/makonbook-api/internal/platform/scope"
)

// A support teacher's small picture is the photo they chose; without one, the
// school's portrait; without either, none.
func TestTeacherPhoto(t *testing.T) {
	svc, pool, _ := setup(t)
	ctx := t.Context()
	in := TeacherInput{TeacherID: 3, OfficeID: 1, Subjects: []string{"math"}, NoticeHours: 2, Active: true}
	if _, err := svc.AddTeacher(ctx, scope.Offices{All: true}, "Super", in); err != nil {
		t.Fatal(err)
	}
	is := func(when, want string) {
		t.Helper()
		v, err := svc.StudentView(ctx, 11)
		if err != nil || len(v.Teachers) != 1 {
			t.Fatalf("%s: %d teachers, %v", when, len(v.Teachers), err)
		}
		got := ""
		if u := v.Teachers[0].PhotoURL; u != nil {
			got = *u
		}
		if got != want {
			t.Fatalf("%s: %q, want %q", when, got, want)
		}
	}
	do := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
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

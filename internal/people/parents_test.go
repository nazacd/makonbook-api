package people_test

import (
	"testing"

	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

// Parents' numbers (spec 12.5): each valid mobile number of a student's
// contact persons in E.164, once, with who they are; fixed lines and junk
// dropped; a student the run didn't read keeps theirs; an active student
// read with no valid number is a HolliHop issue, resolved once one comes.
// Every number here is invented.
func TestParentPhones(t *testing.T) {
	pool := testdb.New(t)
	s := baseSnapshot()
	s.Students[0].Parents = []people.Parent{
		{WhoIs: "Onasi", Mobile: "90 300 00 01", Phone: "+998 71 200 00 00"}, // a mobile and a Tashkent fixed line
		{WhoIs: "Otasi", Mobile: "+998903000002"},
		{WhoIs: "Buvisi", Mobile: "+998903000002"}, // the same number again
	}
	s.Students[1].Parents = []people.Parent{{WhoIs: "Мама", Mobile: "12345"}} // not a number
	// Student 4 has no contact person at all; student 3 is a sibling with none either.
	res := apply(t, pool, s)
	if res.ParentPhones != 2 || res.ParentPhonesDropped != 2 {
		t.Errorf("kept %d, dropped %d", res.ParentPhones, res.ParentPhonesDropped)
	}
	if got := scalar[string](t, pool, `SELECT string_agg(phone || '=' || who_is, ',' ORDER BY position) FROM parent_contacts WHERE student_client_id = 1`); got != "+998903000001=Onasi,+998903000002=Otasi" {
		t.Errorf("student 1's parents: %s", got)
	}
	issues := func() map[int32]string {
		rows, err := pool.Query(t.Context(), `SELECT person_id, detail FROM data_quality_issues WHERE kind = 'parent_phone_missing' AND resolved_at IS NULL`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[int32]string{}
		for rows.Next() {
			var id int32
			var d string
			_ = rows.Scan(&id, &d)
			out[id] = d
		}
		return out
	}
	got := issues()
	if _, ok := got[1]; ok || got[2] == "" || got[4] == "" || len(got) != 3 { // 2 (junk), 3 and 4 (no contact person)
		t.Errorf("issues: %v", got)
	}
	// An incremental run that doesn't read student 1 keeps their numbers; one
	// that reads student 2 with a valid number resolves their issue.
	s.StudentsComplete = false
	s.Students = []people.Student{s.Students[1]}
	s.Students[0].Parents = []people.Parent{{WhoIs: "Мама", Mobile: "+998 93 300 00 03"}}
	apply(t, pool, s)
	if n := scalar[int](t, pool, `SELECT count(*)::int FROM parent_contacts WHERE student_client_id = 1`); n != 2 {
		t.Errorf("student 1 lost their parents: %d", n)
	}
	if got := issues(); got[2] != "" {
		t.Errorf("student 2's issue stays: %v", got)
	}
}

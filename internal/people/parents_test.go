package people_test

import (
	"fmt"
	"strings"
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

// contacts reads the parents' numbers of a student, by position.
const contacts = `SELECT coalesce(string_agg(phone, ',' ORDER BY position), '') FROM parent_contacts WHERE student_client_id = `

const openParentIssues = `SELECT count(*)::int FROM data_quality_issues WHERE kind = 'parent_phone_missing' AND resolved_at IS NULL`

// HolliHop not sending the contact persons isn't sending none: what is kept
// stays, and nobody becomes an issue (review H1).
func TestParentsNotSent(t *testing.T) {
	pool := testdb.New(t)
	s := baseSnapshot()
	for i := range s.Students {
		s.Students[i].Parents = []people.Parent{{Mobile: fmt.Sprintf("+99890300000%d", i)}}
	}
	apply(t, pool, s)
	for i := range s.Students {
		s.Students[i].Parents, s.Students[i].ParentsNotSent = nil, true
	}
	res := apply(t, pool, s)
	if res.ParentsNotSent != len(s.Students) {
		t.Errorf("not sent: %d of %d", res.ParentsNotSent, len(s.Students))
	}
	if got := scalar[string](t, pool, contacts+"1"); got != "+998903000000" {
		t.Errorf("student 1's number: %q", got)
	}
	if n := scalar[int](t, pool, openParentIssues); n != 0 {
		t.Errorf("%d issues", n)
	}
	// Sent and empty: the number goes, and the student is an issue.
	s.Students[0].ParentsNotSent = false
	apply(t, pool, s)
	if got := scalar[string](t, pool, contacts+"1"); got != "" || scalar[int](t, pool, openParentIssues) != 1 {
		t.Errorf("an empty list: %q", got)
	}
}

// manyStudents: n active students of baseSnapshot's kind, one parent each.
func manyStudents(n int) people.Snapshot {
	s := baseSnapshot()
	first := s.Students[0]
	s.Students = nil
	for i := range n {
		st := first
		st.ClientID, st.PhoneRaw = int32(100+i), fmt.Sprintf("+9989020010%02d", i) //nolint:gosec // small
		st.Parents = []people.Parent{{Mobile: fmt.Sprintf("+9989030010%02d", i)}}
		s.Students = append(s.Students, st)
	}
	s.Enrollments = nil
	return s
}

// A run that would drop many of the stored numbers keeps them all, unless an
// admin allowed it (review H1); a few going is a change like any other.
func TestParentsGuard(t *testing.T) {
	pool := testdb.New(t)
	stored := `SELECT count(*)::int FROM parent_contacts`
	s := manyStudents(40)
	apply(t, pool, s)
	for i := range 8 { // exactly 20 percent, and fewer than ten
		s.Students[i].Parents = nil
	}
	if res := apply(t, pool, s); res.ParentPhonesKept != nil || scalar[int](t, pool, stored) != 32 {
		t.Fatalf("a small drop: %+v", res.ParentPhonesKept)
	}
	for i := range 28 {
		s.Students[i].Parents = nil
	}
	res := apply(t, pool, s)
	if k := res.ParentPhonesKept; k == nil || k.Stored != 32 || k.WouldDrop != 20 || scalar[int](t, pool, stored) != 32 {
		t.Fatalf("a big drop: %+v, %d stored", k, scalar[int](t, pool, stored))
	}
	if n := scalar[int](t, pool, openParentIssues); n != 8 {
		t.Errorf("%d issues, want 8 as before", n)
	}
	s.AllowMassChange = true
	if res := apply(t, pool, s); res.ParentPhonesKept != nil || scalar[int](t, pool, stored) != 12 {
		t.Errorf("allowed: %+v", res.ParentPhonesKept)
	}
}

// A student sent twice (two branches) is written once (review L1).
func TestParentsOfAStudentSentTwice(t *testing.T) {
	pool := testdb.New(t)
	s := baseSnapshot()
	s.Students[0].Parents = []people.Parent{{WhoIs: "Onasi", Mobile: "+998903000001"}}
	s.Students = append(s.Students, s.Students[0])
	apply(t, pool, s)
	if got := scalar[string](t, pool, contacts+"1"); got != "+998903000001" {
		t.Errorf("student 1's number: %q", got)
	}
}

// HolliHop's UseMobileBySystem is kept for the mobile, not used yet; a
// student who left loses their parents' numbers and gets them back on
// returning; a number on more than 5 students is an issue (review L7).
func TestParentNumbersKept(t *testing.T) {
	pool := testdb.New(t)
	no := false
	s := manyStudents(7)
	s.Students[0].Parents = []people.Parent{{Mobile: "+998903000001", Phone: "+998903000002", MobileBySystem: &no}}
	apply(t, pool, s)
	if got := scalar[string](t, pool, `SELECT string_agg(coalesce(use_by_system::text, '-'), ',' ORDER BY position) FROM parent_contacts WHERE student_client_id = 100`); got != "false,-" {
		t.Errorf("use_by_system: %s", got)
	}
	left := s
	left.Students = append([]people.Student{}, s.Students...)
	left.Students[0].StatusID = 3 // left
	apply(t, pool, left)
	if n := scalar[int](t, pool, `SELECT (SELECT count(*) FROM parent_contacts WHERE student_client_id = 100)::int + (SELECT count(*) FROM parent_contacts_read WHERE student_client_id = 100)::int`); n != 0 {
		t.Errorf("a former student's parents are kept: %d rows", n)
	}
	apply(t, pool, s)
	if got := scalar[string](t, pool, contacts+"100"); got != "+998903000001,+998903000002" {
		t.Errorf("back: %q", got)
	}
	shared := `SELECT count(*)::int FROM data_quality_issues WHERE kind = 'parent_phone_shared' AND resolved_at IS NULL`
	for i := range s.Students[:5] {
		s.Students[i].Parents = []people.Parent{{Mobile: "+998900000000"}}
	}
	apply(t, pool, s)
	if n := scalar[int](t, pool, shared); n != 0 {
		t.Errorf("on 5 students: %d issues", n)
	}
	s.Students[5].Parents = []people.Parent{{Mobile: "+998900000000"}}
	apply(t, pool, s)
	if n := scalar[int](t, pool, shared); n != 6 {
		t.Errorf("on 6 students: %d issues", n)
	}
	if d := scalar[string](t, pool, `SELECT detail FROM data_quality_issues WHERE kind = 'parent_phone_shared' LIMIT 1`); strings.Contains(d, "998900000000") || !strings.Contains(d, "on 6 students") {
		t.Errorf("the issue: %s", d)
	}
}

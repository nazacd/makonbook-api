package satresults

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/nazacd/makonbook-api/internal/hollihop"

	"github.com/nazacd/makonbook-api/internal/platform/testdb"
	db "github.com/nazacd/makonbook-api/internal/satresults/satresultsdb"
)

func TestDecideWithClaude(t *testing.T) {
	g := school()
	test := d("2026-03-14")
	math1 := in(1, "2025-12-01", "")
	eng2 := in(2, "2025-10-01", "")
	yes := NameVerdict{Same: true, Reason: "Rakhmatov and Рахматов are one name"}
	no := NameVerdict{Same: false, Reason: "a different first name"}
	for _, c := range []struct {
		name     string
		cands    []Candidate
		verdicts map[int32]NameVerdict
		want     Outcome
		who      int32
		why      string
	}{
		{"its yes matches, partly alike", []Candidate{cand(1, 0.85, math1)}, map[int32]NameVerdict{1: yes}, Matched, 1, "Claude: the same person (Rakhmatov and Рахматов are one name)"},
		{"its yes matches, 0.92", []Candidate{cand(1, 0.92, math1)}, map[int32]NameVerdict{1: yes}, Matched, 1, ""},
		{"its no waits for a person", []Candidate{cand(1, 0.92, math1)}, map[int32]NameVerdict{1: no}, Unclear, 0, "Claude: not the same person (a different first name)"},
		{"the one it says", []Candidate{cand(1, 0.9, math1), cand(2, 0.88, eng2)}, map[int32]NameVerdict{1: no, 2: yes}, Matched, 2, ""},
		{"two yes: the rules for namesakes", []Candidate{cand(1, 0.9, math1), cand(2, 0.9, in(2, "2024-01-01", "2024-06-01"))}, map[int32]NameVerdict{1: yes, 2: yes}, Matched, 1, ""},
		{"a closer name joined later", []Candidate{cand(2, 0.98, in(1, "2026-04-01", "")), cand(1, 0.85, math1)}, map[int32]NameVerdict{1: yes}, Later, 0, ""},
		{"not asked: as before", []Candidate{cand(1, 0.75, math1)}, map[int32]NameVerdict{}, Unknown, 0, ""},
	} {
		got := g.Decide(c.cands, test, 0, c.verdicts)
		if got.Outcome != c.want || (c.who != 0 && (got.Student == nil || got.Student.ID != c.who)) || (c.why != "" && got.Why != c.why) {
			t.Errorf("%s: %+v", c.name, got)
		}
		if got.Outcome == Unclear && got.Partly {
			t.Errorf("%s: Claude's no waits for a person, not for the Online department", c.name)
		}
	}
}

// fakeNames answers from a list and counts what it was asked.
type fakeNames struct {
	same  map[string]bool
	asked []string
	err   error
}

func (f *fakeNames) Same(_ context.Context, cert, student string, groups []string) (NameVerdict, error) {
	f.asked = append(f.asked, cert+" / "+student)
	if f.err != nil {
		return NameVerdict{}, f.err
	}
	return NameVerdict{Same: f.same[student], Reason: "because " + strings.Join(groups, ", ")}, nil
}

func (f *fakeNames) Model() string { return "fake" }

func TestCheckNames(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	s := NewService(pool, fakeHH{})
	q := db.New(pool)
	b, err := s.lib.get(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	test := d("2026-03-14")
	math1 := in(1, "2025-12-01", "")
	cands := []Candidate{
		{Found: Found{Person: Person{ID: 1, Name: "TESTBEK SINOVOV"}, Likeness: Likeness{Score: 0.88, Weakest: 0.8}}, Enrollments: []hollihop.EdUnitStudent{math1}},
	}

	// No checker: nothing asked.
	if v, err := s.checkNames(ctx, q, b, "Testbek Sinovv", cands, test); err != nil || v != nil {
		t.Fatalf("off: %v %v", v, err)
	}
	f := &fakeNames{same: map[string]bool{"TESTBEK SINOVOV": true}}
	s.SetNameChecker(f)
	v, err := s.checkNames(ctx, q, b, "Testbek Sinovv", cands, test)
	if err != nil || !v[1].Same || len(f.asked) != 1 || !strings.Contains(v[1].Reason, "MR SANJAR ADV MATH") {
		t.Fatalf("asked: %v %v %v", v, f.asked, err)
	}
	// Asked once: the second time it's what was kept.
	if v, err := s.checkNames(ctx, q, b, "Testbek  SINOVV", cands, test); err != nil || !v[1].Same || len(f.asked) != 1 {
		t.Errorf("kept: %v %v %v", v, f.asked, err)
	}
	// An answer to older instructions is asked again.
	if _, err := pool.Exec(ctx, `UPDATE sat_name_checks SET prompt = $1`, namePromptVersion-1); err != nil {
		t.Fatal(err)
	}
	if v, err := s.checkNames(ctx, q, b, "Testbek  SINOVV", cands, test); err != nil || !v[1].Same || len(f.asked) != 2 {
		t.Errorf("asked again: %v %v %v", v, f.asked, err)
	}
	if v, err := s.checkNames(ctx, q, b, "Testbek  SINOVV", cands, test); err != nil || !v[1].Same || len(f.asked) != 2 {
		t.Errorf("kept with the new instructions: %v %v %v", v, f.asked, err)
	}
	// 0.95 and above needs no asking.
	sure := []Candidate{cands[0]}
	sure[0].Score = 0.96
	if v, err := s.checkNames(ctx, q, b, "Someone Else", sure, test); err != nil || v != nil || len(f.asked) != 2 {
		t.Errorf("sure: %v %v", v, err)
	}
	// It fails: the names are matched as before.
	f.err = errors.New("down")
	if v, err := s.checkNames(ctx, q, b, "Another Name", cands, test); err != nil || v != nil {
		t.Errorf("failing: %v %v", v, err)
	}
}

// A student who doesn't let the AI read about them (spec 45.1): no name is
// sent, neither theirs nor the certificate's about somebody else, and a person
// decides. What was said before still holds.
func TestCheckNamesWithheld(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	s := NewService(pool, fakeHH{})
	q := db.New(pool)
	b, err := s.lib.get(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeNames{same: map[string]bool{"TESTBEK SINOVOV": true}}
	s.SetNameChecker(f)
	test := d("2026-03-14")
	math1 := in(1, "2025-12-01", "")
	one := Candidate{Found: Found{Person: Person{ID: 1, Name: "TESTBEK SINOVOV"}, Likeness: Likeness{Score: 0.88, Weakest: 0.8}}, Enrollments: []hollihop.EdUnitStudent{math1}}
	two := Candidate{Found: Found{Person: Person{ID: 2, Name: "TESTBEK SINOV"}, Likeness: Likeness{Score: 0.86, Weakest: 0.8}}, Enrollments: []hollihop.EdUnitStudent{math1}}
	if _, err := pool.Exec(ctx, `INSERT INTO person_permissions (person_kind, person_id, what, allowed) VALUES ('student', 2, 'ai', false), ('student', 1, 'ai', true)`); err != nil {
		t.Fatal(err)
	}
	v, err := s.checkNames(ctx, q, b, "Testbek Sinovv", []Candidate{one, two}, test)
	if err != nil || len(f.asked) != 0 || !v[1].Withheld || !v[2].Withheld {
		t.Fatalf("withheld: %v, asked %v, %v", v, f.asked, err)
	}
	if got := b.groups.Decide([]Candidate{one, two}, test, 0, v); got.Outcome != Unclear || !strings.HasPrefix(got.Why, "Not checked: ") {
		t.Errorf("a person decides: %+v", got)
	}
	var kept int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM sat_name_checks`).Scan(&kept); err != nil || kept != 0 {
		t.Errorf("%d answers kept that nobody gave (%v)", kept, err)
	}
	// Whoever it could be counts, a candidate or not: one with exactly that
	// name who joined after the test, one further down the list, someone
	// only HolliHop's new list knows, a web account, a teacher.
	later := cand(3, 1, in(1, "2026-05-01", ""))
	for what, sql := range map[string]string{
		"a student not asked about": `INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids) VALUES (3, 3, 'Testbek', 'Sinovv', '', '{}');
			INSERT INTO person_permissions (person_kind, person_id, what, allowed) VALUES ('student', 3, 'ai', false)`,
		"a web account by the name it chose": `INSERT INTO students (client_id, hh_student_id, first_name, last_name, first_name_custom, last_name_custom, phone_raw, office_ids, source) VALUES (-1000005, -1000005, 'Student', '', 'Testbek', 'Sinovv', '', '{}', 'self');
			INSERT INTO person_permissions (person_kind, person_id, what, allowed) VALUES ('student', -1000005, 'ai', false)`,
		"a name that waits": `INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids, source) VALUES (-1000006, -1000006, 'Student', '', '', '{}', 'self');
			INSERT INTO person_permissions (person_kind, person_id, what, allowed) VALUES ('student', -1000006, 'ai', false);
			INSERT INTO moderation_waiting (kind, person_kind, person_id, body) VALUES ('first_name', 'student', -1000006, 'Testbek'), ('last_name', 'student', -1000006, 'Sinovv')`,
		"a teacher": `INSERT INTO teachers (id, first_name, last_name, phone_raw, fired) VALUES (7, 'Testbek', 'Sinovv', '', false);
			INSERT INTO person_permissions (person_kind, person_id, what, allowed) VALUES ('teacher', 7, 'ai', false)`,
		"a teacher by the staff list": `INSERT INTO teachers (id, first_name, last_name, phone_raw, fired) VALUES (8, 'T', 'S', '', false);
			INSERT INTO staff (name, teacher_id) VALUES ('Sinovv Testbek', 8);
			INSERT INTO person_permissions (person_kind, person_id, what, allowed) VALUES ('teacher', 8, 'ai', false)`,
		"HolliHop's list alone": `INSERT INTO person_permissions (person_kind, person_id, what, allowed) VALUES ('student', 1, 'ai', false)`,
	} {
		if _, err := pool.Exec(ctx, `DELETE FROM person_permissions`); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		cert := "Testbek Sinovv"
		if strings.HasPrefix(what, "HolliHop") {
			cert = "Testbek Sinovov" // student 1's name there
		}
		v, err := s.checkNames(ctx, q, b, cert, []Candidate{later, two}, test)
		if err != nil || len(f.asked) != 0 || !v[2].Withheld {
			t.Errorf("%s: %v, asked %v, %v", what, v, f.asked, err)
		}
	}
	// Somebody else only a little alike doesn't hold it back; a student alike
	// who said no does, however little.
	for _, c := range []struct {
		id   int32
		asks int
	}{{5, 1}, {2, 0}} {
		f.asked = nil
		if _, err := pool.Exec(ctx, `DELETE FROM person_permissions; DELETE FROM sat_name_checks;
			INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids) VALUES (5, 5, 'Testbek', 'Sinorov', '', '{}'), (2, 2, 'Somebody', 'Else', '', '{}') ON CONFLICT DO NOTHING`); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO person_permissions (person_kind, person_id, what, allowed) VALUES ('student', $1, 'ai', false)`, c.id); err != nil {
			t.Fatal(err)
		}
		if l := NewDirectory([]Person{{ID: 5, Name: "Testbek Sinorov"}}).Find("Testbek Sinovv", 1, floor); len(l) != 1 || l[0].Score >= sure {
			t.Fatalf("the names are to be between floor and sure: %v", l)
		}
		if v, err := s.checkNames(ctx, q, b, "Testbek Sinovv", []Candidate{two}, test); err != nil || len(f.asked) != c.asks || v[2].Withheld != (c.asks == 0) {
			t.Errorf("%d said no: %v, asked %v, %v", c.id, v, f.asked, err)
		}
	}
	f.asked = nil
	// Nor when it can't be told who said no.
	if _, err := pool.Exec(ctx, `DELETE FROM person_permissions; ALTER TABLE person_permissions RENAME TO away`); err != nil {
		t.Fatal(err)
	}
	if v, err := s.checkNames(ctx, q, b, "Testbek Sinovv", []Candidate{two}, test); err != nil || len(f.asked) != 0 || !v[2].Withheld {
		t.Errorf("not known: %v, asked %v, %v", v, f.asked, err)
	}
	// Somebody with quite another name said no: asked.
	if _, err := pool.Exec(ctx, `ALTER TABLE away RENAME TO person_permissions; INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids) VALUES (4, 4, 'Dilnoza', 'Karimova', '', '{}');
		INSERT INTO person_permissions (person_kind, person_id, what, allowed) VALUES ('student', 4, 'ai', false)`); err != nil {
		t.Fatal(err)
	}
	if v, err := s.checkNames(ctx, q, b, "Testbek Sinovv", []Candidate{one}, test); err != nil || !v[1].Same || len(f.asked) != 1 {
		t.Errorf("nobody alike: %v %v %v", v, f.asked, err)
	}
}

func TestClaudeNames(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "msg_1", "type": "message", "role": "assistant", "model": got["model"],
			"content":     []map[string]any{{"type": "text", "text": `{"same":true,"reason":"Rakhmatov is Рахматов."}`}},
			"stop_reason": "end_turn", "usage": map[string]any{"input_tokens": 10, "output_tokens": 5},
		})
	}))
	t.Cleanup(srv.Close)
	c := NewClaudeNames("test-key", "", option.WithBaseURL(srv.URL))
	v, err := c.Same(t.Context(), "Aziz Rakhmatov", "РАХМАТОВ АЗИЗ АКМАЛОВИЧ", []string{"ADV MATH 15:30"})
	if err != nil || !v.Same || v.Reason != "Rakhmatov is Рахматов." {
		t.Fatalf("verdict %+v %v", v, err)
	}
	if got["model"] != DefaultNameModel {
		t.Errorf("model %v", got["model"])
	}
	oc, _ := got["output_config"].(map[string]any)
	if format, _ := oc["format"].(map[string]any); oc["effort"] != "low" || format["type"] != "json_schema" {
		t.Errorf("output config %v", oc)
	}
	if _, ok := got["thinking"]; ok {
		t.Error("thinking is left to the model")
	}
	var msgs strings.Builder
	enc := json.NewEncoder(&msgs)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(got["messages"])
	for _, want := range []string{"Aziz Rakhmatov", "АКМАЛОВИЧ", "ADV MATH 15:30", "<certificate_name>"} {
		if !strings.Contains(msgs.String(), want) {
			t.Errorf("the prompt lacks %q: %s", want, msgs.String())
		}
	}
	// The instructions warn that the office mistypes names.
	sys, _ := json.Marshal(got["system"])
	if !strings.Contains(string(sys), "administrators do not type students' names correctly") {
		t.Errorf("the instructions don't warn of the office's typing: %s", sys)
	}
}

func TestClaudeNamesRefuses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"msg_2","type":"message","role":"assistant","model":"m","content":[],"stop_reason":"refusal","usage":{"input_tokens":10,"output_tokens":0}}`)
	}))
	t.Cleanup(srv.Close)
	c := NewClaudeNames("test-key", "", option.WithBaseURL(srv.URL))
	if v, err := c.Same(t.Context(), "A B", "A B", nil); err == nil {
		t.Errorf("a refusal is no answer: %+v", v)
	}
}

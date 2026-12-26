package app

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// A teacher's booking (spec 36.7), the parents' diary (12.6) and the parents'
// teachers (12.7) speak of the same lessons and people: the lessons a student
// is busy in are the ones their parents see coming, also two on one day; a
// support session is no lesson; and a support teacher with bookings has no
// number and no username for parents, on any page.
func TestBookingsAndParents(t *testing.T) {
	p := newPanel(t)
	p.exec(`DELETE FROM lesson_days;
INSERT INTO schedule_items (id, group_id, begin_time, end_time, weekdays, classroom, teacher_ids) VALUES (3, 7, '16:00', '17:30', 127, '5', '{3}');
INSERT INTO lesson_days (group_id, date, minutes, schedule_item_ids)
  SELECT 7, (now() AT TIME ZONE 'Asia/Tashkent')::date + d, 90, CASE d WHEN 3 THEN '{1,3}'::int[] ELSE '{1}' END FROM unnest(ARRAY[1, 3, 6, 9, 14]) d;
INSERT INTO teachers (id, first_name, last_name, phone_raw, login_phone, fired, telegram_username, telegram_confirmed_at) VALUES (20, 'Gulya', 'Support', '90 777 66 55', '+998907776655', false, 'gulya_support', now());
INSERT INTO support_teachers (teacher_id, office_id, subjects, added_by) VALUES (20, 1, '{math}', 't');
INSERT INTO support_attachments (teacher_id, support_teacher_id, attached_by) VALUES (3, 20, 't');
INSERT INTO support_hours (teacher_id, weekday, starts, ends) SELECT 20, d, '09:00', '20:00' FROM generate_series(1, 7) d;
INSERT INTO parent_codes (student_client_id, code) VALUES (11, '10011')`)
	_, teacher := p.signIn("90 000 00 03", "0003")
	if s, b := p.do("POST", "/v1/auth/password", "", teacher, map[string]any{"current_password": "0003", "new_password": "a-good-password"}); s != 204 {
		t.Fatalf("password: %d %v", s, b)
	}
	_, b := p.do("POST", "/v1/parent/login", "", "", map[string]any{"code": "10011", "device_id": "phone"})
	parent, _ := b["token"].(string)

	const bookings = "/v1/teacher/support-bookings"
	s, b := p.do("GET", bookings+"/options?group_id=7&students=11", "", teacher, nil)
	if s != 200 {
		t.Fatalf("options: %d %v", s, b)
	}
	slots := b["slots"].([]any)
	if len(slots) == 0 {
		t.Fatalf("no free time: %v", b)
	}
	slot := slots[0].(map[string]any)["starts_at"]
	var topic any
	for _, x := range b["topics"].([]any) {
		topic = x.(map[string]any)["id"]
	}
	if s, b := p.do("POST", bookings, "", teacher, map[string]any{"key": "00000000-0000-4000-8000-0000000000b1", "student_ids": []int{11}, "starts_at": slot, "topic_id": topic}); s != 201 {
		t.Fatalf("book: %d %v", s, b)
	}

	// The same lessons, to the minute, on both sides.
	_, b = p.do("GET", bookings+"/options?group_id=7&students=11", "", teacher, nil)
	var busy, coming []string
	at14 := func(v any) (time.Time, bool) {
		x, err := time.Parse(time.RFC3339, v.(string))
		if err != nil {
			t.Fatal(err)
		}
		return x.UTC(), x.Before(time.Now().AddDate(0, 0, 13))
	}
	add := func(to *[]string, from, until any) {
		a, in := at14(from)
		z, _ := at14(until)
		if in {
			*to = append(*to, fmt.Sprint(a.Format(time.RFC3339), " ", z.Format(time.RFC3339)))
		}
	}
	sessions := 0
	for _, st := range b["students"].([]any) {
		if m := st.(map[string]any); m["id"] == 11.0 {
			for _, x := range m["busy"].([]any) {
				if y := x.(map[string]any); y["kind"] == "lesson" {
					add(&busy, y["starts_at"], y["ends_at"])
				} else {
					sessions++
				}
			}
		}
	}
	now := time.Now().In(time.FixedZone("school", 5*3600))
	for _, month := range []string{now.Format("2006-01")} {
		_, d := p.do("GET", "/v1/parent/diary?month="+month, "", parent, nil)
		for _, day := range d["coming"].([]any) {
			for _, l := range day.(map[string]any)["lessons"].([]any) {
				m := l.(map[string]any)
				if m["state"] != "planned" {
					t.Errorf("a lesson to come: %v", m)
				}
				add(&coming, m["starts_at"], m["ends_at"])
			}
		}
	}
	// The diary ends with the month; the booking goes on.
	busy = slices.DeleteFunc(busy, func(x string) bool {
		start, _ := time.Parse(time.RFC3339, strings.Fields(x)[0])
		return start.In(now.Location()).Format("2006-01") != now.Format("2006-01")
	})
	slices.Sort(busy)
	slices.Sort(coming)
	if len(coming) == 0 && now.AddDate(0, 0, 1).Month() == now.Month() {
		t.Error("no lessons to compare")
	}
	if !slices.Equal(busy, coming) || sessions != 1 {
		t.Errorf("busy %v\ncoming %v, %d sessions", busy, coming, sessions)
	}
	_, home := p.do("GET", "/v1/parent/home", "", parent, nil)
	if next, _ := home["next_lesson"].(map[string]any); next == nil || at(next, "group.name") != "Math A" {
		t.Errorf("the next lesson: %v", home["next_lesson"])
	}

	// The support teacher: by name, nowhere with a number, a username or an id of the bookings.
	_, page := p.do("GET", "/v1/parent/teachers", "", parent, nil)
	if l := page["support_teachers"].([]any); len(l) != 1 || at(l[0].(map[string]any), "name") != "Gulya Support" {
		t.Errorf("support teachers: %v", page)
	}
	for _, path := range []string{"home", "diary", "grades", "teachers", "child", "attendance", "homework-checks", "rating", "notifications", "reports"} {
		_, b := p.do("GET", "/v1/parent/"+path, "", parent, nil)
		raw, _ := json.Marshal(b)
		for _, no := range []string{"777", "gulya_support", "bookings"} {
			if strings.Contains(string(raw), no) {
				t.Errorf("%s tells %q: %s", path, no, raw)
			}
		}
	}
}

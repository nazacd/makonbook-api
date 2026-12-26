package app

import (
	"encoding/json"
	"strings"
	"testing"
)

// The phone's way through a booking (spec 36.7), over HTTP: the sheet in one
// call, the first time offered, the booking, who sees what, cancelling.
func TestSupportBookings(t *testing.T) {
	p := newPanel(t)
	p.exec(`INSERT INTO support_teachers (teacher_id, office_id, subjects, room, added_by) VALUES (4, 1, '{math}', '7', 'x');
		INSERT INTO support_hours (teacher_id, weekday, starts, ends) SELECT 4, d, '16:00', '20:00' FROM generate_series(1, 7) d`)
	const path = "/v1/teacher/support-bookings"
	want := func(what string, status int, body map[string]any, wantStatus int, wantCode string) {
		t.Helper()
		if code, _ := at(body, "error.code").(string); status != wantStatus || code != wantCode {
			t.Fatalf("%s: %d %v, want %d %s", what, status, body, wantStatus, wantCode)
		}
	}
	password := func(phone, last4 string) string {
		_, token := p.signIn(phone, last4)
		if s, b := p.do("POST", "/v1/auth/password", "", token, map[string]any{"new_password": "a strong one"}); s != 204 {
			t.Fatalf("password: %d %v", s, b)
		}
		return token
	}
	teacher, support, student := password("90 000 00 03", "0003"), password("90 000 00 04", "0004"), password("90 000 00 11", "0011")

	// Nobody attached yet: kindly said, nothing refused.
	s, b := p.do("GET", path+"/options?group_id=7", "", teacher, nil)
	if s != 200 || b["why_not"] != "no_support_teacher" || b["support_teacher"] != nil || len(b["students"].([]any)) != 1 || len(b["slots"].([]any)) != 0 {
		t.Fatalf("nobody attached: %d %v", s, b)
	}
	p.exec(`INSERT INTO support_attachments (teacher_id, support_teacher_id, attached_by) VALUES (3, 4, 'x')`)
	s, b = p.do("GET", path+"/options", "", student, nil)
	want("a student", s, b, 403, "forbidden")
	s, b = p.do("GET", path+"/options?students=ali", "", teacher, nil)
	want("not an id", s, b, 422, "invalid_support")

	_, b = p.do("GET", path+"/options?group_id=7&students=11", "", teacher, nil)
	slot, _ := b["slots"].([]any)[0].(map[string]any)
	topic := b["topics"].([]any)[0].(map[string]any)
	if b["why_not"] != nil || slot["suits"] != true || topic["subject"] != "math" || b["join"] == nil {
		t.Fatalf("the sheet: %v", b)
	}
	in := map[string]any{"key": "11111111-1111-4111-8111-111111111111", "student_ids": []int{11}, "starts_at": slot["starts_at"], "topic_id": topic["id"], "note": "Between us"}
	s, b = p.do("POST", path, "", teacher, in)
	want("book", s, b, 201, "")
	id := path + "/" + b["id"].(string)
	if s, b := p.do("POST", path, "", teacher, in); s != 200 || path+"/"+b["id"].(string) != id {
		t.Fatalf("again: %d %v", s, b)
	}
	in["key"] = "22222222-2222-4222-8222-222222222222"
	s, b = p.do("POST", path, "", teacher, in)
	want("the same time", s, b, 409, "support_slot_taken")
	if near, _ := at(b, "error.nearest").([]any); len(near) != 3 {
		t.Fatalf("nearest: %v", b)
	}

	// The student sees who booked, never the note; the support teacher both.
	_, b = p.do("GET", "/v1/me/support", "", student, nil)
	raw, _ := json.Marshal(b)
	req := b["requests"].([]any)[0].(map[string]any)
	if strings.Contains(string(raw), "Between us") || at(req, "booked_by.name") != "Sarvar Karimov" || b["teachers"].([]any)[0].(map[string]any)["yours"] != true {
		t.Fatalf("the student's page: %s", raw)
	}
	_, b = p.do("GET", "/v1/me/notifications", "", student, nil)
	if raw, _ = json.Marshal(b); strings.Contains(string(raw), "Between us") || !strings.Contains(string(raw), "Booked by Sarvar Karimov.") {
		t.Fatalf("the student is told: %s", raw)
	}
	_, b = p.do("GET", "/v1/teacher/support", "", support, nil)
	raw, _ = json.Marshal(b["sessions"])
	if !strings.Contains(string(raw), "Between us") || !strings.Contains(string(raw), `"booked_by":{"id":3,"name":"Sarvar Karimov"}`) {
		t.Fatalf("the planner: %s", raw)
	}
	session := b["sessions"].([]any)[0].(map[string]any)["id"].(string)
	s, b = p.do("GET", "/v1/teacher/support/sessions/"+session+"/slots", "", teacher, nil)
	want("a teacher who gives no support", s, b, 403, "not_support_teacher")
	_, b = p.do("GET", "/v1/teacher/support/sessions/"+session+"/slots", "", support, nil)
	to := b["slots"].([]any)[1].(map[string]any)["starts_at"]
	if s, b := p.do("POST", "/v1/teacher/support/sessions/"+session+"/move", "", support, map[string]any{"starts_at": to}); s != 200 {
		t.Fatalf("move: %d %v", s, b)
	}
	if _, b := p.do("GET", id, "", teacher, nil); b["starts_at"] != to {
		t.Fatalf("moved: %v", b)
	}
	// The panel says who booked.
	_, b = p.do("GET", "/v1/admin/support/lessons", "novza", "", nil)
	raw, _ = json.Marshal(b["sessions"])
	if !strings.Contains(string(raw), `"teacher":{"id":3,"name":"Sarvar Karimov"}`) {
		t.Fatalf("the panel: %s", raw)
	}

	s, b = p.do("POST", id+"/cancel", "", teacher, map[string]any{"reason": ""})
	want("no reason", s, b, 422, "invalid_support")
	s, b = p.do("POST", id+"/cancel", "", teacher, map[string]any{"reason": "They passed"})
	want("cancel", s, b, 200, "")
	s, b = p.do("PUT", id, "", teacher, map[string]any{"starts_at": to})
	want("change what is cancelled", s, b, 409, "support_closed")
	s, b = p.do("GET", id, "", support, nil)
	want("not theirs", s, b, 404, "not_found")
	if _, b := p.do("GET", path, "", teacher, nil); len(b["coming"].([]any)) != 0 || len(b["past"].([]any)) != 1 {
		t.Fatalf("the list: %v", b)
	}
}

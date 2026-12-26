package support

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/platform/scope"
)

// Beside the other tests' people (Monday 7 December, 09:00; notice 2 hours):
// teacher 3 has Math A (Mon, Wed 10:00 to 12:00) with Ali 11 and Bek 12;
// teacher 8 has Math C (Tue 15:00 to 16:30) with Ali and Lola 14. Kamola 5
// is the support teacher of both, Tuesdays and Thursdays 14:00 to 18:00;
// Umid 9 is another support teacher, on Fridays.
const bookingFixtures = `
INSERT INTO teachers (id, first_name, last_name, phone_raw, fired) VALUES (8, 'Nodir', 'Saidov', '', false), (9, 'Umid', 'Rasulov', '', false);
INSERT INTO groups (id, name, discipline, level, learning_type, office_id) VALUES (17, 'Math C', 'ADV MATH', '', 'GROUP', 1), (18, 'English D', '', '', 'GROUP', 1);
INSERT INTO schedule_items (id, group_id, begin_time, end_time, weekdays, classroom, teacher_ids) VALUES
  (11, 17, '15:00', '16:30', 2, '', '{8}'), (12, 18, '14:00', '15:00', 8, '', '{5}');
INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids) VALUES (14, 4, 'Lola', 'Karimova', '', '{2}');
INSERT INTO enrollments (group_id, student_client_id, weekdays) VALUES (17, 11, 0), (17, 14, 0);
INSERT INTO support_teachers (teacher_id, office_id, subjects, room, active, added_by) VALUES (5, 1, '{math}', '7', true, 'x'), (9, 1, '{}', '', true, 'x');
INSERT INTO support_hours (teacher_id, weekday, starts, ends) VALUES (5, 2, '14:00', '18:00'), (5, 4, '14:00', '18:00'), (9, 5, '10:00', '12:00');
INSERT INTO support_attachments (teacher_id, support_teacher_id, attached_by) VALUES (3, 5, 'x'), (8, 5, 'x');
INSERT INTO support_topics (id, subject, name, minutes, capacity) VALUES (101, 'math', 'Algebra', 60, 3), (102, 'math', 'Geometry', 90, 10), (103, 'english', 'Commas', 60, 10);
SELECT setval('support_topics_id_seq', 1000);
`

func bookingSetup(t *testing.T) (*Service, *pgxpool.Pool, *time.Time) {
	svc, pool, now := setup(t)
	if _, err := pool.Exec(t.Context(), bookingFixtures); err != nil {
		t.Fatal(err)
	}
	return svc, pool, now
}

// dec is a time in December 2026.
func dec(day, hour, minute int) time.Time {
	return time.Date(2026, 12, day, hour, minute, 0, 0, time.UTC)
}

const (
	key1 = "00000000-0000-4000-8000-000000000001"
	key2 = "00000000-0000-4000-8000-000000000002"
	key3 = "00000000-0000-4000-8000-000000000003"
)

func mustBook(t *testing.T, svc *Service, teacher int32, in BookInput) Booking {
	t.Helper()
	b, _, err := svc.Book(t.Context(), teacher, in)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// told is what a person was told, the latest last.
func told(t *testing.T, pool *pgxpool.Pool, kind string, id int32) []string {
	t.Helper()
	rows, err := pool.Query(context.Background(), `SELECT title || ' / ' || body || ' / ' || link FROM notifications WHERE person_kind = $1 AND person_id = $2 ORDER BY id`, kind, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func last(in []string) string {
	if len(in) == 0 {
		return ""
	}
	return in[len(in)-1]
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql); err != nil {
		t.Fatal(err)
	}
}

func slotAt(slots []Slot, at time.Time) *Slot {
	for i := range slots {
		if slots[i].StartsAt.Equal(at) {
			return &slots[i]
		}
	}
	return nil
}

func TestBookOptions(t *testing.T) {
	svc, pool, _ := bookingSetup(t)
	ctx := t.Context()

	o, err := svc.BookOptions(ctx, 3, OptionsInput{GroupID: 7, Students: []int32{11}, TopicID: 101})
	if err != nil {
		t.Fatal(err)
	}
	if o.WhyNot != nil || o.SupportTeacher == nil || o.SupportTeacher.ID != 5 || *o.Subject != "math" || len(o.Topics) != 2 || o.Minutes != 60 || o.Until != "2026-12-20" {
		t.Fatalf("options: %+v", o)
	}
	if len(o.Students) != 2 || !o.Students[0].Chosen || o.Students[1].Chosen || o.Students[1].ID != 12 {
		t.Fatalf("the group's students: %+v", o.Students)
	}
	// Math A, their mornings, is in nobody's way; Ali's Math C is.
	if len(o.Students[1].Busy) != 0 || len(o.Students[0].Busy) != 2 || o.Students[0].Busy[0].Name != "Math C" {
		t.Fatalf("what they have: %+v", o.Students)
	}
	// Tuesday 8: Kamola checks homework in Math C at 15:00 for 15 minutes,
	// and Ali has Math C until 16:30. Bek doesn't.
	if s := slotAt(o.Slots, dec(8, 14, 0)); s == nil || !s.Suits || len(s.Busy) != 0 {
		t.Fatalf("Tue 14:00: %+v", s)
	}
	for _, at := range []time.Time{dec(8, 14, 30), dec(8, 15, 0)} {
		if s := slotAt(o.Slots, at); s != nil {
			t.Fatalf("over the homework check: %+v", s)
		}
	}
	if s := slotAt(o.Slots, dec(8, 15, 15)); s == nil || s.Suits || len(s.Busy) != 1 || s.Busy[0] != 11 {
		t.Fatalf("Tue 15:15, during Ali's lesson: %+v", s)
	}
	if s := slotAt(o.Slots, dec(8, 16, 30)); s == nil || !s.Suits {
		t.Fatalf("Tue 16:30, right after it: %+v", s)
	}
	// Thursday: Kamola teaches English D from 14:00 to 15:00 herself.
	if slotAt(o.Slots, dec(10, 14, 0)) != nil || slotAt(o.Slots, dec(10, 15, 0)) == nil {
		t.Fatal("Thursday: her own lesson")
	}
	// The last start that fits, and nothing after 14 days.
	if slotAt(o.Slots, dec(10, 17, 0)) == nil || slotAt(o.Slots, dec(10, 17, 30)) != nil || slotAt(o.Slots, dec(22, 14, 0)) != nil {
		t.Fatal("the edges of the hours and of the days")
	}
	// Those that suit first, each by time.
	seen := false
	for i, s := range o.Slots {
		seen = seen || !s.Suits
		if (seen && s.Suits) || (i > 0 && s.Suits == o.Slots[i-1].Suits && !o.Slots[i-1].StartsAt.Before(s.StartsAt)) {
			t.Fatalf("the order at %d: %+v", i, o.Slots)
		}
	}
	// Bek alone can come on Tuesday at 15:15: seen without another call.
	if o, _ := svc.BookOptions(ctx, 3, OptionsInput{Students: []int32{12}}); !slotAt(o.Slots, dec(8, 15, 15)).Suits || len(o.Students) != 1 {
		t.Fatalf("Bek: %+v", o.Students)
	}
	// A longer topic has its own times.
	if o, _ := svc.BookOptions(ctx, 3, OptionsInput{GroupID: 7, TopicID: 102}); o.Minutes != 90 || slotAt(o.Slots, dec(8, 14, 0)) != nil {
		t.Fatalf("90 minutes before the check: %+v", o.Minutes)
	}
	// Not somebody else's students.
	if _, err := svc.BookOptions(ctx, 3, OptionsInput{Students: []int32{14}}); !isInput(err) {
		t.Fatalf("another teacher's student: %v", err)
	}
	// A cancelled lesson: HolliHop's lesson days win over the weekly schedule
	// as far as they go (the Tuesday isn't there, the Wednesday is).
	exec(t, pool, `INSERT INTO lesson_days (group_id, date, minutes, schedule_item_ids) VALUES (7, '2026-12-07', 120, '{1}'), (7, '2026-12-09', 120, '{1}')`)
	if o, _ := svc.BookOptions(ctx, 3, OptionsInput{Students: []int32{11}, TopicID: 101}); slotAt(o.Slots, dec(8, 15, 0)) == nil || slotAt(o.Slots, dec(15, 15, 0)) != nil {
		t.Fatal("a cancelled lesson frees the time; the next week's stays")
	}

	// Why not.
	why := func(want string) {
		t.Helper()
		o, err := svc.BookOptions(ctx, 3, OptionsInput{GroupID: 7})
		if err != nil || o.WhyNot == nil || *o.WhyNot != want || o.Message == nil || len(o.Slots) != 0 || len(o.Students) != 2 {
			t.Fatalf("%s: %+v %v", want, o.With, err)
		}
	}
	exec(t, pool, `DELETE FROM support_hours WHERE teacher_id = 5`)
	why(whyNoHours)
	exec(t, pool, `UPDATE support_teachers SET active = false WHERE teacher_id = 5`)
	why(whyOff)
	exec(t, pool, `DELETE FROM support_attachments`)
	why(CodeNoSupport)
	if _, _, err := svc.Book(ctx, 3, BookInput{Key: key1, StudentIDs: []int32{11}, StartsAt: dec(8, 14, 0), TopicID: 101}); code(err) != CodeNoSupport {
		t.Fatalf("booking with nobody: %v", err)
	}
}

func TestBook(t *testing.T) {
	svc, pool, now := bookingSetup(t)
	ctx := t.Context()
	in := BookInput{Key: key1, StudentIDs: []int32{12, 11, 12}, StartsAt: dec(8, 14, 0), TopicID: 101, Note: "Weak in signs"}

	// What can't be.
	bad := in
	bad.StudentIDs = []int32{14}
	if _, _, err := svc.Book(ctx, 3, bad); !isInput(err) {
		t.Fatalf("not their student: %v", err)
	}
	bad = in
	bad.TopicID = 103
	if _, _, err := svc.Book(ctx, 3, bad); !isInput(err) {
		t.Fatalf("a subject Kamola doesn't give: %v", err)
	}
	bad = in
	bad.StartsAt = dec(22, 14, 0)
	if _, _, err := svc.Book(ctx, 3, bad); !isInput(err) {
		t.Fatalf("over 14 days: %v", err)
	}
	bad = in
	bad.StartsAt = dec(8, 15, 15)
	var slot *SlotError
	if _, _, err := svc.Book(ctx, 3, bad); !errors.As(err, &slot) || len(slot.Clashes) != 1 || slot.Clashes[0].Student.Name != "Ali Valiyev" ||
		slot.Clashes[0].Busy.Name != "Math C" || len(slot.Nearest) != 3 || !strings.Contains(slot.Message, "Ali Valiyev has Math C then") {
		t.Fatalf("over Ali's lesson: %v %+v", err, slot)
	}
	for _, s := range slot.Nearest {
		if len(s.Busy) != 0 {
			t.Fatalf("nearest: %+v", slot.Nearest)
		}
	}
	if n := count(t, pool, `SELECT count(*) FROM support_sessions`) + count(t, pool, `SELECT count(*) FROM notifications`); n != 0 {
		t.Fatalf("something was made: %d", n)
	}

	// Bek waits for Algebra already: his own request is booked.
	bek, err := svc.Request(ctx, 12, RequestInput{TeacherID: 5, TopicID: 101, Note: "fractions"})
	if err != nil {
		t.Fatal(err)
	}
	b, again, err := svc.Book(ctx, 3, in)
	if err != nil || again {
		t.Fatal(err)
	}
	if b.Status != BookingBooked || len(b.Students) != 2 || b.Topic.Name != "Algebra" || b.SupportTeacher.Name != "Kamola Nazarova" || b.Room != "7" ||
		!b.EndsAt.Equal(dec(8, 15, 0)) || !b.CanChange || !b.CanCancel || b.Problem != nil || b.Others != 0 || b.Note != "Weak in signs" {
		t.Fatalf("booked: %+v", b)
	}
	// The same key books nothing more.
	if b2, again, err := svc.Book(ctx, 3, in); err != nil || !again || b2.ID != b.ID {
		t.Fatalf("again: %+v %v %v", b2, again, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM support_requests`); n != 2 {
		t.Fatalf("places: %d", n)
	}
	r := requestOf(t, svc, 12, bek.ID)
	if r.Status != StatusBooked || r.BookedBy == nil || r.BookedBy.Name != "Sarvar Karimov" || r.Note != "fractions" || !r.CanCancel {
		t.Fatalf("Bek's request: %+v", r)
	}
	// Told: the student with what to do, never the note; the support teacher.
	if m := last(told(t, pool, "student", 11)); !strings.Contains(m, "Tue 8 Dec, 14:00 with Kamola Nazarova, Room 7. Booked by Sarvar Karimov. Can't come? Cancel in the app before Tue 8 Dec, 12:00. / /support") ||
		strings.Contains(m, "Weak") {
		t.Fatalf("Ali is told: %s", m)
	}
	if m := last(told(t, pool, "teacher", 5)); !strings.HasPrefix(m, "Booked by Sarvar Karimov: Algebra / Tue 8 Dec, 14:00, ") || !strings.Contains(m, "Note: Weak in signs") {
		t.Fatalf("Kamola is told: %s", m)
	}
	// Her planner shows whose it is; a student's page never the note.
	p, err := svc.Planner(ctx, 5)
	if err != nil || len(p.Sessions) != 1 || len(p.Sessions[0].Bookings) != 1 || p.Sessions[0].Bookings[0].Note != "Weak in signs" ||
		p.Sessions[0].Bookings[0].Teacher.ID != 3 || p.Sessions[0].Students[0].BookedBy == nil || p.Sessions[0].Taken != 2 {
		t.Fatalf("planner: %+v %v", p.Sessions, err)
	}
	// Bookings don't use up what students may ask themselves.
	if n := count(t, pool, `SELECT count(*) FROM support_requests WHERE asked`); n != 1 {
		t.Fatalf("asked: %d", n)
	}

	// Another teacher at the same time: the nearest free ones.
	lola := BookInput{Key: key2, StudentIDs: []int32{14}, StartsAt: dec(8, 14, 0), TopicID: 101}
	slot = nil
	if _, _, err := svc.Book(ctx, 8, lola); !errors.As(err, &slot) || len(slot.Clashes) != 0 || len(slot.Nearest) != 3 || !slot.Nearest[0].StartsAt.Equal(dec(8, 16, 30)) {
		t.Fatalf("taken: %v %+v", err, slot)
	}
	// They join it instead: one place is left, and the topic is the same.
	o, err := svc.BookOptions(ctx, 8, OptionsInput{GroupID: 17, Students: []int32{14}, TopicID: 101})
	if err != nil || len(o.Join) != 1 || !o.Join[0].SameTopic || o.Join[0].Places != 1 || !o.Join[0].Suits || len(o.Join[0].Busy) != 1 {
		t.Fatalf("to join: %+v %v", o.Join, err)
	}
	joined := mustBook(t, svc, 8, BookInput{Key: key2, StudentIDs: []int32{14}, SessionID: o.Join[0].SessionID})
	if joined.SessionID != b.SessionID || joined.Others != 2 || len(joined.Students) != 1 {
		t.Fatalf("joined: %+v", joined)
	}
	var full *FullError
	if _, _, err := svc.Book(ctx, 8, BookInput{Key: key3, StudentIDs: []int32{14}, SessionID: b.SessionID}); !errors.As(err, &full) || full.Places != 0 {
		t.Fatalf("full: %v", err)
	}

	// Lola cancels for herself: that booking is over, the session goes on.
	lolas := func() StudentRequest {
		v, err := svc.StudentView(ctx, 14)
		if err != nil {
			t.Fatal(err)
		}
		return v.Requests[0]
	}
	if r, err := svc.Cancel(ctx, 14, lolas().ID, ""); err != nil || *r.CancelledByWho != "student" {
		t.Fatalf("Lola cancels: %+v %v", r, err)
	}
	if b8, _ := svc.Booking(ctx, 8, joined.ID); b8.Status != BookingCancelled || *b8.CancelledBy != "student" || b8.CanChange {
		t.Fatalf("her teacher's booking: %+v", b8)
	}
	if m := last(told(t, pool, "teacher", 8)); !strings.HasPrefix(m, "Lola Karimova can't come: Algebra / Tue 8 Dec, 14:00. Nobody of your students is left") || !strings.HasSuffix(m, "/support-bookings/"+joined.ID) {
		t.Fatalf("her teacher is told: %s", m)
	}
	if b, _ = svc.Booking(ctx, 3, b.ID); b.Status != BookingBooked || b.Others != 0 {
		t.Fatalf("the session goes on: %+v", b)
	}

	// Two hours before, nobody cancels online any more; then who came.
	*now = dec(8, 12, 30)
	if _, err := svc.Cancel(ctx, 12, bek.ID, ""); code(err) != CodeTooLate {
		t.Fatalf("too late: %v", err)
	}
	*now = dec(8, 15, 5)
	if _, err := svc.SetMissed(ctx, 5, bek.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CompleteSession(ctx, 5, b.SessionID); err != nil {
		t.Fatal(err)
	}
	list, err := svc.Bookings(ctx, 3, 0, 0)
	if err != nil || len(list.Coming) != 0 || len(list.Past) != 1 || list.Past[0].Status != BookingHeld || list.Past[0].CanCancel ||
		list.Past[0].Students[0].Status != StatusDone || list.Past[0].Students[1].Status != StatusMissed {
		t.Fatalf("who came: %+v %v", list, err)
	}
	if _, err := svc.CancelBooking(ctx, 3, b.ID, "late"); code(err) != CodeClosed {
		t.Fatalf("cancelling what was held: %v", err)
	}
	if _, err := svc.Booking(ctx, 8, b.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another teacher's booking: %v", err)
	}
	// The topic is proposed the next time.
	if o, _ := svc.BookOptions(ctx, 3, OptionsInput{GroupID: 7}); o.Topic == nil || *o.Topic != 101 || len(o.Recent) != 1 {
		t.Fatalf("recent: %+v", o.Recent)
	}
}

func TestLastStudentEndsTheSession(t *testing.T) {
	svc, pool, _ := bookingSetup(t)
	ctx := t.Context()
	b := mustBook(t, svc, 3, BookInput{Key: key1, StudentIDs: []int32{11, 12}, StartsAt: dec(8, 14, 0), TopicID: 101})
	for i, student := range []int32{11, 12} {
		v, _ := svc.StudentView(ctx, student)
		if _, err := svc.Cancel(ctx, student, v.Requests[0].ID, "a test at school"); err != nil {
			t.Fatal(err)
		}
		b, _ = svc.Booking(ctx, 3, b.ID)
		if want := []string{BookingBooked, BookingCancelled}[i]; b.Status != want {
			t.Fatalf("after %d left: %+v", i+1, b)
		}
	}
	if n := count(t, pool, `SELECT count(*) FROM support_sessions WHERE status = 'cancelled'`); n != 1 {
		t.Fatal("the session goes on with nobody")
	}
	if m := last(told(t, pool, "teacher", 5)); !strings.Contains(m, "Nobody is left, so the lesson is cancelled.") {
		t.Fatalf("Kamola: %s", m)
	}
	if m := told(t, pool, "teacher", 3); len(m) != 2 || !strings.Contains(m[0], "Reason: a test at school.") {
		t.Fatalf("Sarvar: %v", m)
	}
	// The time is free again.
	if o, _ := svc.BookOptions(ctx, 3, OptionsInput{Students: []int32{11}, TopicID: 101}); slotAt(o.Slots, dec(8, 14, 0)) == nil {
		t.Fatal("the time is still taken")
	}
	// A session the support teacher planned stays with nobody in it.
	res, err := svc.Plan(ctx, 5, PlanInput{TopicID: 101, StartsAt: dec(8, 14, 0), Open: true})
	if err != nil {
		t.Fatal(err)
	}
	mustBook(t, svc, 3, BookInput{Key: key2, StudentIDs: []int32{11}, SessionID: res.Session})
	v, _ := svc.StudentView(ctx, 11)
	if _, err := svc.Cancel(ctx, 11, v.Requests[0].ID, ""); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `SELECT count(*) FROM support_sessions WHERE status = 'scheduled'`); n != 1 {
		t.Fatal("Kamola's own session went")
	}
}

func TestOwnWords(t *testing.T) {
	svc, pool, _ := bookingSetup(t)
	ctx := t.Context()
	b := mustBook(t, svc, 3, BookInput{Key: key1, StudentIDs: []int32{11}, StartsAt: dec(8, 14, 0), TopicText: "  Monday's   test "})
	if b.Topic.Name != "Monday's test" || b.Topic.Subject != "math" {
		t.Fatalf("own words: %+v", b.Topic)
	}
	// Written again: the same one; the office's by its name.
	b2 := mustBook(t, svc, 3, BookInput{Key: key2, StudentIDs: []int32{11}, StartsAt: dec(10, 15, 0), TopicText: "MONDAY'S test", OnlyMine: true})
	b3 := mustBook(t, svc, 3, BookInput{Key: key3, StudentIDs: []int32{11}, StartsAt: dec(10, 16, 0), TopicText: "algebra"})
	if b2.Topic.ID != b.Topic.ID || b3.Topic.ID != 101 || !b2.OnlyMine {
		t.Fatalf("topics: %+v %+v", b2.Topic, b3.Topic)
	}
	// Always an hour, as the sheet said, though the office's topic of that name
	// is longer.
	b4 := mustBook(t, svc, 3, BookInput{Key: "00000000-0000-4000-8000-000000000009", StudentIDs: []int32{12}, StartsAt: dec(10, 17, 0), TopicText: "Geometry"})
	if b4.Topic.ID != 102 || !b4.EndsAt.Equal(dec(10, 18, 0)) {
		t.Fatalf("an hour: %+v", b4)
	}
	if o, _ := svc.BookOptions(ctx, 3, OptionsInput{Students: []int32{12}, OwnWords: true, TopicID: 102}); o.Minutes != 60 || o.OwnWordsMinutes != 60 || o.Topic != nil {
		t.Fatalf("the sheet: %+v", o)
	}
	if o, _ := svc.BookOptions(ctx, 3, OptionsInput{BookingID: b4.ID}); o.Minutes != 60 {
		t.Fatalf("it keeps its length: %d", o.Minutes)
	}
	at := dec(17, 17, 0)
	if b4, _ = svc.ChangeBooking(ctx, 3, b4.ID, ChangeInput{StartsAt: &at}); !b4.EndsAt.Equal(dec(17, 18, 0)) {
		t.Fatalf("moved: %+v", b4)
	}
	if _, err := svc.CancelBooking(ctx, 3, b4.ID, "x"); err != nil {
		t.Fatal(err)
	}
	// Nobody chooses from them, and the office doesn't list them.
	v, _ := svc.StudentView(ctx, 12)
	if len(v.Topics) != 3 || len(v.Teachers[0].Sessions) != 1 {
		t.Fatalf("a student sees: %+v %+v", v.Topics, v.Teachers[0].Sessions)
	}
	if topics, _ := svc.Topics(ctx); len(topics) != 3 {
		t.Fatalf("the office sees %d", len(topics))
	}
	if _, err := svc.SaveTopic(ctx, scope.Offices{All: true}, 0, TopicInput{Subject: "math", Name: "Monday's test", Minutes: 60, Capacity: 5, Active: true}); err != nil {
		t.Fatalf("the office may have one of that name: %v", err)
	}
	if o, _ := svc.BookOptions(ctx, 3, OptionsInput{GroupID: 7}); len(o.Recent) != 3 {
		t.Fatalf("recent: %+v", o.Recent)
	}
	// Umid gives both subjects, and no group says one: the teacher does.
	exec(t, pool, `UPDATE groups SET name = 'A1' WHERE id = 7; UPDATE support_attachments SET support_teacher_id = 9 WHERE teacher_id = 3`)
	in := BookInput{Key: "00000000-0000-4000-8000-000000000004", StudentIDs: []int32{12}, StartsAt: dec(11, 10, 0), TopicText: "Essay"}
	if _, _, err := svc.Book(ctx, 3, in); !isInput(err) {
		t.Fatalf("no subject: %v", err)
	}
	in.Subject = "english"
	if b := mustBook(t, svc, 3, in); b.Topic.Subject != "english" || b.SupportTeacher.ID != 9 {
		t.Fatalf("with one: %+v", b)
	}
}

func TestChangeBooking(t *testing.T) {
	svc, pool, _ := bookingSetup(t)
	ctx := t.Context()
	b := mustBook(t, svc, 3, BookInput{Key: key1, StudentIDs: []int32{11}, StartsAt: dec(8, 14, 0), TopicID: 101})
	exec(t, pool, `UPDATE notifications SET dedup_key = 'support-soon:`+b.SessionID+`:s11' WHERE person_kind = 'student' AND person_id = 11`)

	// Half an hour later is over the check; her own place isn't in the way
	// of 16:30.
	at := dec(8, 14, 30)
	var slot *SlotError
	if _, err := svc.ChangeBooking(ctx, 3, b.ID, ChangeInput{StartsAt: &at}); !errors.As(err, &slot) {
		t.Fatalf("over a check: %v", err)
	}
	at = dec(8, 16, 30)
	moved, err := svc.ChangeBooking(ctx, 3, b.ID, ChangeInput{StartsAt: &at})
	if err != nil || moved.SessionID != b.SessionID || !moved.StartsAt.Equal(at) || !moved.EndsAt.Equal(dec(8, 17, 30)) {
		t.Fatalf("moved: %+v %v", moved, err)
	}
	if m := last(told(t, pool, "student", 11)); !strings.HasPrefix(m, "Support lesson moved: Algebra / Tue 8 Dec, 16:30 with Kamola Nazarova, Room 7, not Tue 8 Dec, 14:00. Moved by Sarvar Karimov.") {
		t.Fatalf("Ali: %s", m)
	}
	if n := count(t, pool, `SELECT count(*) FROM notifications WHERE dedup_key IS NOT NULL`); n != 0 {
		t.Fatal("the reminder won't come again")
	}
	// Another student and topic, with a note.
	note := "Bring the test"
	ids := []int32{12}
	changed, err := svc.ChangeBooking(ctx, 3, b.ID, ChangeInput{StudentIDs: &ids, TopicID: 102, Note: &note, Reason: "Ali is fine now"})
	if err != nil || changed.Topic.ID != 102 || !changed.EndsAt.Equal(dec(8, 18, 0)) || changed.Note != note || len(changed.Students) != 2 {
		t.Fatalf("changed: %+v %v", changed, err)
	}
	if m := last(told(t, pool, "student", 11)); !strings.Contains(m, "took you off it, so you don't need to come. Reason: Ali is fine now.") {
		t.Fatalf("Ali is taken off: %s", m)
	}
	if m := last(told(t, pool, "student", 12)); !strings.HasPrefix(m, "Support lesson booked: Geometry") {
		t.Fatalf("Bek is booked: %s", m)
	}
	if changed.Students[0].Status != StatusCancelled || *changed.Students[0].CancelledBy != "teacher" {
		t.Fatalf("Ali's place: %+v", changed.Students[0])
	}
	// Ali again: the place he had.
	ids = []int32{11, 12}
	if changed, err = svc.ChangeBooking(ctx, 3, b.ID, ChangeInput{StudentIDs: &ids}); err != nil || len(changed.Students) != 2 || changed.Students[0].Status != StatusBooked {
		t.Fatalf("Ali is back: %+v %v", changed, err)
	}

	// With somebody else's student in it, only this booking moves.
	other := mustBook(t, svc, 8, BookInput{Key: key2, StudentIDs: []int32{14}, SessionID: b.SessionID})
	at = dec(10, 15, 0)
	if _, err := svc.ChangeBooking(ctx, 3, b.ID, ChangeInput{TopicID: 101}); !isInput(err) {
		t.Fatalf("another topic for everybody: %v", err)
	}
	moved, err = svc.ChangeBooking(ctx, 3, b.ID, ChangeInput{StartsAt: &at})
	if err != nil || moved.SessionID == b.SessionID || moved.Others != 0 || len(moved.Students) != 2 {
		t.Fatalf("moved apart: %+v %v", moved, err)
	}
	if o, _ := svc.Booking(ctx, 8, other.ID); o.Status != BookingBooked || o.Others != 0 || !o.StartsAt.Equal(dec(8, 16, 30)) {
		t.Fatalf("the other stays: %+v", o)
	}
	// And joins the other again: the session it leaves ends.
	moved, err = svc.ChangeBooking(ctx, 3, b.ID, ChangeInput{SessionID: other.SessionID})
	if err != nil || moved.SessionID != other.SessionID || moved.Others != 1 {
		t.Fatalf("into a planned one: %+v %v", moved, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM support_sessions WHERE status = 'scheduled'`); n != 1 {
		t.Fatalf("sessions left: %d", n)
	}

	// Cancelling needs a word why; then the students don't wait for a time.
	if _, err := svc.CancelBooking(ctx, 3, b.ID, " "); !isInput(err) {
		t.Fatalf("no reason: %v", err)
	}
	gone, err := svc.CancelBooking(ctx, 3, b.ID, "They passed the test")
	if err != nil || gone.Status != BookingCancelled || *gone.CancelledBy != "teacher" || gone.CanChange || gone.Students[0].Status != StatusCancelled {
		t.Fatalf("cancelled: %+v %v", gone, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM support_requests WHERE status = 'waiting'`); n != 0 {
		t.Fatal("somebody waits")
	}
	if o, _ := svc.Booking(ctx, 8, other.ID); o.Status != BookingBooked {
		t.Fatal("the other one's lesson went too")
	}
	at = dec(10, 16, 0)
	if _, err := svc.ChangeBooking(ctx, 3, b.ID, ChangeInput{StartsAt: &at}); code(err) != CodeClosed {
		t.Fatalf("moving what they cancelled: %v", err)
	}
}

func TestSupportTeacherCancelsAndMoves(t *testing.T) {
	svc, pool, _ := bookingSetup(t)
	ctx := t.Context()
	// Bek asked himself; Ali didn't.
	if _, err := svc.Request(ctx, 12, RequestInput{TeacherID: 5, TopicID: 101}); err != nil {
		t.Fatal(err)
	}
	b := mustBook(t, svc, 3, BookInput{Key: key1, StudentIDs: []int32{11, 12}, StartsAt: dec(8, 14, 0), TopicID: 101})

	// She moves it: the times that suit both, then in one step.
	s, err := svc.SessionSlots(ctx, 5, b.SessionID)
	if err != nil || len(s.Students) != 2 || len(s.Slots) == 0 || !s.Slots[0].Suits || slotAt(s.Slots, dec(8, 15, 15)).Suits {
		t.Fatalf("slots: %+v %v", s, err)
	}
	var slot *SlotError
	if _, err := svc.MoveSession(ctx, 5, b.SessionID, dec(8, 15, 15)); !errors.As(err, &slot) || len(slot.Clashes) != 1 {
		t.Fatalf("over Ali's lesson: %v", err)
	}
	if _, err := svc.MoveSession(ctx, 9, b.SessionID, dec(10, 15, 0)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("not hers: %v", err)
	}
	if _, err := svc.MoveSession(ctx, 5, b.SessionID, dec(10, 15, 0)); err != nil {
		t.Fatal(err)
	}
	if b, _ = svc.Booking(ctx, 3, b.ID); !b.StartsAt.Equal(dec(10, 15, 0)) {
		t.Fatalf("moved: %+v", b)
	}
	if m := last(told(t, pool, "teacher", 3)); !strings.HasPrefix(m, "Support lesson moved: Algebra / Thu 10 Dec, 15:00, not Tue 8 Dec, 14:00. Kamola Nazarova moved it.") {
		t.Fatalf("Sarvar: %s", m)
	}

	// She cancels: Ali doesn't go back to waiting for something he never
	// asked; Bek does. Sarvar chooses another time for both in one step.
	if _, err := svc.CancelSession(ctx, 5, b.SessionID, "I'm ill"); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `SELECT count(*) FROM support_requests WHERE status = 'waiting' AND student_client_id = 12`); n != 1 {
		t.Fatal("Bek's own request doesn't wait")
	}
	if n := count(t, pool, `SELECT count(*) FROM support_requests WHERE status = 'cancelled' AND student_client_id = 11`); n != 1 {
		t.Fatal("Ali waits")
	}
	if m := last(told(t, pool, "student", 11)); !strings.Contains(m, "Sarvar Karimov can choose another time: you'll get a message. You don't need to do anything. I'm ill") {
		t.Fatalf("Ali: %s", m)
	}
	if m := last(told(t, pool, "teacher", 3)); !strings.Contains(m, "is cancelled by Kamola Nazarova. Reason: I'm ill. You can choose another time") {
		t.Fatalf("Sarvar: %s", m)
	}
	l, _ := svc.Bookings(ctx, 3, 0, 0)
	if len(l.Coming) != 1 || l.Coming[0].Status != BookingCancelled || !l.Coming[0].CanChange || *l.Coming[0].CancelledBy != "support_teacher" {
		t.Fatalf("to book again: %+v", l.Coming)
	}
	o, err := svc.BookOptions(ctx, 3, OptionsInput{BookingID: b.ID})
	if err != nil || len(o.Students) != 2 || *o.Topic != 101 {
		t.Fatalf("options again: %+v %v", o.Students, err)
	}
	at := dec(8, 16, 30)
	if b, err = svc.ChangeBooking(ctx, 3, b.ID, ChangeInput{StartsAt: &at}); err != nil || b.Status != BookingBooked || b.CancelledBy != nil ||
		b.Students[0].Status != StatusBooked || b.Students[1].Status != StatusBooked {
		t.Fatalf("booked again: %+v %v", b, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM support_requests`); n != 2 {
		t.Fatalf("places: %d", n)
	}

	// She takes Ali out: Sarvar is told, Bek stays.
	p, _ := svc.Planner(ctx, 5)
	for _, st := range p.Sessions[0].Students {
		if st.Student.ID == 11 {
			if _, err := svc.CancelRequest(ctx, 5, st.RequestID, "not needed"); err != nil {
				t.Fatal(err)
			}
		}
	}
	if m := last(told(t, pool, "teacher", 3)); !strings.HasPrefix(m, "Ali Valiyev is off the support lesson: Algebra") {
		t.Fatalf("Sarvar: %s", m)
	}
	if v, _ := svc.StudentView(ctx, 11); *v.Requests[0].CancelledByWho != "support_teacher" || *v.Requests[0].CancelledBy != "teacher" {
		t.Fatalf("Ali's page: %+v", v.Requests[0])
	}

	// Taking out the last one ends it; it can be booked again all the same.
	last1 := mustBook(t, svc, 3, BookInput{Key: key2, StudentIDs: []int32{11}, StartsAt: dec(10, 16, 0), TopicID: 102})
	v, _ := svc.StudentView(ctx, 11)
	if _, err := svc.CancelRequest(ctx, 5, v.Requests[0].ID, ""); err != nil {
		t.Fatal(err)
	}
	if last1, _ = svc.Booking(ctx, 3, last1.ID); last1.Status != BookingCancelled || *last1.CancelledBy != "support_teacher" || !last1.CanChange {
		t.Fatalf("the last one taken out: %+v", last1)
	}

	// Switched off by the office: cancelled, and booked again with the new one.
	if _, err := svc.SwitchOff(ctx, scope.Offices{All: true}, "Aziza", 5, true, ""); err != nil {
		t.Fatal(err)
	}
	if b, _ = svc.Booking(ctx, 3, b.ID); b.Status != BookingCancelled || *b.CancelledBy != "office" || !b.CanChange {
		t.Fatalf("switched off: %+v", b)
	}
	at = dec(11, 10, 0)
	if _, err := svc.ChangeBooking(ctx, 3, b.ID, ChangeInput{StartsAt: &at}); code(err) != CodeNoSupport {
		t.Fatalf("with nobody: %v", err)
	}
	exec(t, pool, `INSERT INTO support_attachments (teacher_id, support_teacher_id, attached_by) VALUES (3, 9, 'x')`)
	if b, err = svc.ChangeBooking(ctx, 3, b.ID, ChangeInput{StartsAt: &at}); err != nil || b.SupportTeacher.ID != 9 || b.Status != BookingBooked || len(b.again) != 1 {
		t.Fatalf("with Umid: %+v %v", b, err)
	}
}

func TestProblems(t *testing.T) {
	svc, pool, now := bookingSetup(t)
	ctx := t.Context()
	b := mustBook(t, svc, 3, BookInput{Key: key1, StudentIDs: []int32{12}, StartsAt: dec(8, 16, 30), TopicID: 101})
	tell := func(want int) {
		t.Helper()
		if n, err := svc.TellProblems(ctx); err != nil || n != want {
			t.Fatalf("told %d, want %d: %v", n, want, err)
		}
	}
	has := func(want string) {
		t.Helper()
		b, err := svc.Booking(ctx, 3, b.ID)
		if err != nil {
			t.Fatal(err)
		}
		if b.Status != BookingBooked || (want == "") != (b.Problem == nil) || (b.Problem != nil && b.Problem.Code != want) {
			t.Fatalf("want %q: %+v %+v", want, b.Status, b.Problem)
		}
	}
	before := len(told(t, pool, "student", 12))
	tell(0)
	has("")
	// Her hours change: it stands, both are told once.
	if _, err := svc.SaveOwnHours(ctx, 5, []Window{{2, "10:00", "12:00"}, {4, "14:00", "18:00"}}); err != nil {
		t.Fatal(err)
	}
	has(ProblemHours)
	tell(1)
	tell(0)
	if m := last(told(t, pool, "teacher", 3)); !strings.HasPrefix(m, "Look at a booked lesson: Algebra / Tue 8 Dec, 16:30. It is outside Kamola Nazarova's weekly hours now. The lesson still stands. You can move it or cancel it. / /support-bookings/") {
		t.Fatalf("Sarvar: %s", m)
	}
	if m := last(told(t, pool, "teacher", 5)); !strings.HasPrefix(m, "Look at a booked lesson: Algebra / Booked by Sarvar Karimov, Tue 8 Dec, 16:30.") {
		t.Fatalf("Kamola: %s", m)
	}
	if p, _ := svc.Planner(ctx, 5); p.Sessions[0].Bookings[0].Problem == nil {
		t.Fatal("her planner doesn't say it")
	}
	// A student's lesson moves onto it in HolliHop.
	exec(t, pool, `UPDATE schedule_items SET begin_time = '16:00', end_time = '18:00' WHERE id = 1;
		INSERT INTO lesson_days (group_id, date, minutes, schedule_item_ids) VALUES (7, '2026-12-08', 120, '{1}'), (17, '2026-12-08', 90, '{11}')`)
	has(ProblemLesson)
	tell(1)
	exec(t, pool, `DELETE FROM lesson_days; UPDATE schedule_items SET begin_time = '10:00', end_time = '12:00' WHERE id = 1;
		UPDATE support_hours SET starts = '14:00', ends = '18:00' WHERE weekday = 2`)
	has("")
	tell(0)
	// A lesson with a homework check moves there.
	exec(t, pool, `UPDATE schedule_items SET begin_time = '17:00', end_time = '18:30' WHERE id = 11`)
	has(ProblemCheck)
	exec(t, pool, `UPDATE schedule_items SET begin_time = '15:00', end_time = '16:30' WHERE id = 11;
		UPDATE schedule_items SET weekdays = 2, begin_time = '17:00', end_time = '18:00' WHERE id = 12`)
	has(ProblemOwn)
	exec(t, pool, `UPDATE schedule_items SET weekdays = 8 WHERE id = 12; UPDATE support_attachments SET support_teacher_id = 9 WHERE teacher_id = 3`)
	has(ProblemDetached)
	exec(t, pool, `UPDATE support_teachers SET active = false WHERE teacher_id = 5`)
	has(ProblemOff)
	tell(1)
	if len(told(t, pool, "student", 12)) != before {
		t.Fatal("the student was told of what isn't settled")
	}
	// Moved in one step, to the support teacher he has now, if he gives the
	// subject.
	at := dec(11, 10, 30)
	exec(t, pool, `UPDATE support_teachers SET subjects = '{english}' WHERE teacher_id = 9`)
	if _, err := svc.ChangeBooking(ctx, 3, b.ID, ChangeInput{StartsAt: &at}); !isInput(err) {
		t.Fatalf("a subject he doesn't give: %v", err)
	}
	exec(t, pool, `UPDATE support_teachers SET subjects = '{}' WHERE teacher_id = 9`)
	moved, err := svc.ChangeBooking(ctx, 3, b.ID, ChangeInput{StartsAt: &at})
	if err != nil || moved.SupportTeacher.ID != 9 || moved.Problem != nil {
		t.Fatalf("moved: %+v %v", moved, err)
	}
	if m := last(told(t, pool, "teacher", 5)); !strings.Contains(m, "Booking cancelled: Algebra") || !strings.Contains(m, "moved it to Umid Rasulov") {
		t.Fatalf("Kamola: %s", m)
	}
	// Nothing is told of a lesson that has begun.
	*now = dec(11, 10, 30)
	exec(t, pool, `DELETE FROM support_attachments`)
	tell(0)
}

func TestOwnSupportTeacherFirst(t *testing.T) {
	svc, pool, _ := bookingSetup(t)
	ctx := t.Context()
	// Lola is of Buxoro's branch alone, but her teacher's support teacher is
	// in Novza; Dana has nobody attached.
	exec(t, pool, `UPDATE groups SET office_id = 2 WHERE id = 17; INSERT INTO support_teachers (teacher_id, office_id, active, added_by) VALUES (4, 2, true, 'x')`)
	v, err := svc.StudentView(ctx, 14)
	if err != nil || len(v.Teachers) != 2 || v.Teachers[0].ID != 5 || !v.Teachers[0].Yours || v.Teachers[0].YoursWith[0].Name != "Nodir Saidov" || v.Teachers[1].Yours {
		t.Fatalf("Lola sees: %+v %v", v.Teachers, err)
	}
	if r, err := svc.Request(ctx, 14, RequestInput{TeacherID: 5, TopicID: 101}); err != nil || r.BookedBy != nil {
		t.Fatalf("she asks her: %+v %v", r, err)
	}
	if v, _ := svc.StudentView(ctx, 13); len(v.Teachers) != 1 || v.Teachers[0].Yours {
		t.Fatalf("Dana sees: %+v", v.Teachers)
	}
}

// Two teachers want the same time at the same moment, many times over: one
// has it, the other hears so with other times; and a student is never in two
// places.
func TestBookAtTheSameMoment(t *testing.T) {
	svc, pool, _ := bookingSetup(t)
	ctx := t.Context()
	for round, at := range []time.Time{dec(8, 14, 0), dec(8, 16, 30), dec(10, 15, 0), dec(10, 16, 0), dec(10, 17, 0)} {
		var wg sync.WaitGroup
		errs := make([]error, 4)
		for i := range errs {
			wg.Go(func() {
				in := BookInput{Key: "00000000-0000-4000-8000-0000000000" + string(rune('1'+round)) + string(rune('0'+i/2)), StartsAt: at, TopicID: 101}
				teacher := int32(3)
				in.StudentIDs = []int32{12}
				if i%2 == 1 {
					teacher, in.StudentIDs = 8, []int32{14}
				}
				_, _, errs[i] = svc.Book(ctx, teacher, in)
			})
		}
		wg.Wait()
		won := 0
		for _, err := range errs {
			var slot *SlotError
			switch {
			case err == nil:
				won++
			case !errors.As(err, &slot):
				t.Fatalf("round %d: %v", round, err)
			}
		}
		if won != 1 {
			t.Fatalf("round %d: %d have the time: %v", round, won, errs)
		}
	}
	// One student, two support teachers, one hour.
	exec(t, pool, `INSERT INTO support_hours (teacher_id, weekday, starts, ends) VALUES (5, 3, '14:00', '18:00'), (9, 3, '14:00', '18:00');
		UPDATE support_attachments SET support_teacher_id = 9 WHERE teacher_id = 8`)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, teacher := range []int32{3, 8} {
		wg.Go(func() {
			_, _, errs[i] = svc.Book(ctx, teacher, BookInput{Key: key1, StudentIDs: []int32{11}, StartsAt: dec(9, 14, 0), TopicID: 101})
		})
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("Ali twice: %v", errs)
	}
	// Everybody leaves while the lesson is cancelled, moved and joined.
	b := mustBook(t, svc, 3, BookInput{Key: key3, StudentIDs: []int32{12}, StartsAt: dec(15, 14, 0), TopicID: 101})
	v, _ := svc.StudentView(ctx, 12)
	at := dec(15, 16, 30)
	for _, f := range []func() error{
		func() error { _, err := svc.Cancel(ctx, 12, v.Requests[0].ID, ""); return err },
		func() error { _, err := svc.CancelSession(ctx, 5, b.SessionID, ""); return err },
		func() error { _, err := svc.ChangeBooking(ctx, 3, b.ID, ChangeInput{StartsAt: &at}); return err },
		func() error { _, err := svc.CancelBooking(ctx, 3, b.ID, "x"); return err },
		func() error { return svc.AdminCancelSession(ctx, scope.Offices{All: true}, b.SessionID, "") },
	} {
		wg.Go(func() {
			if err := f(); err != nil && code(err) == "" && !errors.Is(err, ErrNotFound) && !strings.Contains(err.Error(), "someone else") {
				t.Errorf("at the same moment: %v", err)
			}
		})
	}
	wg.Wait()
	if n := count(t, pool, `SELECT count(*) FROM support_sessions s WHERE status = 'scheduled' AND booked
		AND NOT EXISTS (SELECT 1 FROM support_requests r WHERE r.session_id = s.id AND r.status = 'booked')`); n != 0 {
		t.Fatalf("%d lessons with nobody", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM support_requests r JOIN support_sessions s ON s.id = r.session_id WHERE r.status = 'booked' AND s.status = 'cancelled'`); n != 0 {
		t.Fatalf("%d booked in cancelled lessons", n)
	}
}

package support

import "testing"

// "Only my students" can be changed later.
func TestOnlyMineChanges(t *testing.T) {
	svc, pool, _ := bookingSetup(t)
	ctx := t.Context()
	yes, no := true, false
	b := mustBook(t, svc, 3, BookInput{Key: key(1), StudentIDs: []int32{11}, StartsAt: dec(8, 16, 30), TopicID: 101, OnlyMine: true})
	if r, err := svc.Request(ctx, 12, RequestInput{TeacherID: 5, TopicID: 101}); err != nil || r.Status != StatusWaiting {
		t.Fatalf("Bek joined: %+v %v", r, err)
	}
	// Opened: who waits gets in. Closed again: he stays, nobody new joins.
	b, err := svc.ChangeBooking(ctx, 3, b.ID, ChangeInput{OnlyMine: &no})
	if err != nil || b.OnlyMine || b.Others != 1 {
		t.Fatalf("opened: %+v %v", b, err)
	}
	b, err = svc.ChangeBooking(ctx, 3, b.ID, ChangeInput{OnlyMine: &yes})
	if err != nil || !b.OnlyMine || b.Others != 1 || count(t, pool, `SELECT count(*) FROM support_sessions WHERE open`) != 0 {
		t.Fatalf("closed: %+v %v", b, err)
	}
	// The support teacher opens it: it isn't only his any more, and says so.
	if _, err := svc.ChangeSession(ctx, 5, b.SessionID, SessionChange{Capacity: 3, Room: "7", Open: true}); err != nil {
		t.Fatal(err)
	}
	if b, _ = svc.Booking(ctx, 3, b.ID); b.OnlyMine {
		t.Fatal("it is open")
	}
	// With another teacher's students in it nobody closes it; moving away does.
	mustBook(t, svc, 8, BookInput{Key: key(2), StudentIDs: []int32{14}, SessionID: b.SessionID})
	if _, err := svc.ChangeBooking(ctx, 3, b.ID, ChangeInput{OnlyMine: &yes}); !isInput(err) {
		t.Fatalf("closed to others who are in it: %v", err)
	}
	at := dec(10, 15, 0)
	if b, err = svc.ChangeBooking(ctx, 3, b.ID, ChangeInput{OnlyMine: &yes, StartsAt: &at}); err != nil || !b.OnlyMine || b.Others != 0 {
		t.Fatalf("moved and closed: %+v %v", b, err)
	}
	// Its own session moves along, and opens in the same call.
	at = dec(10, 16, 0)
	was := b.SessionID
	if b, err = svc.ChangeBooking(ctx, 3, b.ID, ChangeInput{OnlyMine: &no, StartsAt: &at}); err != nil || b.OnlyMine || b.SessionID != was || !b.StartsAt.Equal(at) {
		t.Fatalf("moved and opened: %+v %v", b, err)
	}
}

// What the teacher saw when they chose the time isn't told them again; an
// extra lesson of the group is a possible clash, not a refusal.
func TestPossibleClashIsTheTeachersToDecide(t *testing.T) {
	svc, pool, _ := bookingSetup(t)
	ctx := t.Context()
	exec(t, pool, `INSERT INTO schedule_items (id, group_id, begin_date, end_date, begin_time, end_time, weekdays, classroom, teacher_ids)
			VALUES (21, 7, '2026-12-10', '2026-12-10', '16:00', '17:30', 8, '', '{3}')`)
	o, err := svc.BookOptions(ctx, 3, OptionsInput{GroupID: 7, Students: []int32{12}, TopicID: 101})
	if err != nil {
		t.Fatal(err)
	}
	s := slotAt(o.Slots, dec(10, 16, 15)) // her check there is over
	if s == nil || len(s.Busy) != 0 || len(s.Maybe) != 2 || s.Suits {
		t.Fatalf("a possible clash: %+v", s)
	}
	for _, st := range o.Students {
		if st.ID == 12 && (len(st.Busy) != 1 || st.Busy[0].Sure || st.Busy[0].Name != "Math A") {
			t.Fatalf("what Bek may have: %+v", st.Busy)
		}
	}
	b := mustBook(t, svc, 3, BookInput{Key: key(1), StudentIDs: []int32{12}, StartsAt: dec(10, 16, 15), TopicID: 101})
	if b.Problem != nil {
		t.Fatalf("told what they knew: %+v", b.Problem)
	}
	if n, err := svc.TellProblems(ctx); n != 0 || err != nil {
		t.Fatalf("told: %d %v", n, err)
	}
	// Moved there by the support teacher, they don't know: it is said.
	if _, err := svc.MoveSession(ctx, 5, b.SessionID, dec(10, 16, 30)); err != nil {
		t.Fatal(err)
	}
	if b, _ = svc.Booking(ctx, 3, b.ID); b.Problem == nil || b.Problem.Sure {
		t.Fatalf("nothing is said: %+v", b.Problem)
	}
}

package support

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/platform/postgres"
)

// What the review of the bookings found (spec 36.7).

func key(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

// oneEach checks the rule: a student doesn't wait for a topic they have a
// place to come for with the same support teacher, nor has two places in one
// session.
func oneEach(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	if n := count(t, pool, `SELECT count(*) FROM support_requests w JOIN support_requests b USING (student_client_id, teacher_id, topic_id)
		JOIN support_sessions s ON s.id = b.session_id WHERE w.status = 'waiting' AND b.status = 'booked' AND s.status = 'scheduled'`); n != 0 {
		t.Fatalf("%d wait for what they have a place for", n)
	}
}

// bekHas is how many requests Bek has, by status and topic.
func bekHas(t *testing.T, pool *pgxpool.Pool, status string, topic int) int {
	t.Helper()
	return count(t, pool, fmt.Sprintf(`SELECT count(*) FROM support_requests WHERE student_client_id = 12 AND status = '%s' AND topic_id = %d`, status, topic))
}

// Findings 1 and 2, every way a student gets a place while they wait for the
// same topic.
func TestAPlaceSettlesTheWaiting(t *testing.T) {
	ask := func(t *testing.T, svc *Service, student int32, topic int64) {
		t.Helper()
		if r, err := svc.Request(t.Context(), student, RequestInput{TeacherID: 5, TopicID: topic, Note: "mine"}); err != nil || r.Status != StatusWaiting {
			t.Fatalf("ask: %+v %v", r, err)
		}
	}
	t.Run("asked after the support teacher cancelled", func(t *testing.T) {
		svc, pool, _ := bookingSetup(t)
		b := mustBook(t, svc, 3, BookInput{Key: key(1), StudentIDs: []int32{12}, StartsAt: dec(8, 14, 0), TopicID: 101})
		if _, err := svc.CancelSession(t.Context(), 5, b.SessionID, ""); err != nil {
			t.Fatal(err)
		}
		ask(t, svc, 12, 101)
		at := dec(8, 16, 30)
		b, err := svc.ChangeBooking(t.Context(), 3, b.ID, ChangeInput{StartsAt: &at})
		if err != nil || b.Status != BookingBooked || len(b.Students) != 1 || b.Students[0].Status != StatusBooked {
			t.Fatalf("another time: %+v %v", b, err)
		}
		oneEach(t, pool)
		// The place is the request they made: it has their note, and waits
		// again when the lesson goes.
		if bekHas(t, pool, "booked", 101) != 1 || count(t, pool, `SELECT count(*) FROM support_requests WHERE status = 'booked' AND asked AND note = 'mine'`) != 1 {
			t.Fatal("their own request is lost")
		}
	})
	t.Run("the topic changes, alone", func(t *testing.T) {
		svc, pool, _ := bookingSetup(t)
		b := mustBook(t, svc, 3, BookInput{Key: key(1), StudentIDs: []int32{12}, StartsAt: dec(8, 16, 30), TopicID: 101})
		ask(t, svc, 12, 102)
		if _, err := svc.ChangeBooking(t.Context(), 3, b.ID, ChangeInput{TopicID: 102}); err != nil {
			t.Fatal(err)
		}
		oneEach(t, pool)
		// The next Geometry session doesn't take them in again.
		if r, err := svc.Plan(t.Context(), 5, PlanInput{TopicID: 102, StartsAt: dec(10, 15, 0), Open: true}); err != nil || r.Joined != 0 {
			t.Fatalf("planned: %+v %v", r.Joined, err)
		}
	})
	t.Run("the topic changes, others in it", func(t *testing.T) {
		svc, pool, _ := bookingSetup(t)
		b := mustBook(t, svc, 3, BookInput{Key: key(1), StudentIDs: []int32{12}, StartsAt: dec(8, 16, 30), TopicID: 101})
		mustBook(t, svc, 8, BookInput{Key: key(2), StudentIDs: []int32{14}, SessionID: b.SessionID})
		ask(t, svc, 12, 102)
		at := dec(10, 15, 0)
		b, err := svc.ChangeBooking(t.Context(), 3, b.ID, ChangeInput{StartsAt: &at, TopicID: 102})
		if err != nil || len(b.Students) != 1 {
			t.Fatalf("moved: %+v %v", b, err)
		}
		oneEach(t, pool)
	})
	t.Run("joining a planned one, and added to a booking", func(t *testing.T) {
		svc, pool, _ := bookingSetup(t)
		r, err := svc.Plan(t.Context(), 5, PlanInput{TopicID: 101, StartsAt: dec(8, 16, 30), Open: true})
		if err != nil {
			t.Fatal(err)
		}
		// Closed for a while, so that asking waits.
		exec(t, pool, `UPDATE support_sessions SET open = false`)
		ask(t, svc, 12, 101)
		ask(t, svc, 11, 101)
		exec(t, pool, `UPDATE support_sessions SET open = true`)
		b := mustBook(t, svc, 3, BookInput{Key: key(1), StudentIDs: []int32{12}, SessionID: r.Session})
		both := []int32{11, 12}
		if _, err := svc.ChangeBooking(t.Context(), 3, b.ID, ChangeInput{StudentIDs: &both}); err != nil {
			t.Fatal(err)
		}
		oneEach(t, pool)
		if n := count(t, pool, `SELECT count(*) FROM support_requests`); n != 2 {
			t.Fatalf("places: %d", n)
		}
	})
}

// Finding 5: what the student asked for is what they wait for again.
func TestWaitsAgainForTheirOwnTopic(t *testing.T) {
	svc, pool, _ := bookingSetup(t)
	ctx := t.Context()
	if _, err := svc.Request(ctx, 12, RequestInput{TeacherID: 5, TopicID: 102}); err != nil {
		t.Fatal(err)
	}
	b := mustBook(t, svc, 3, BookInput{Key: key(1), StudentIDs: []int32{12}, StartsAt: dec(8, 16, 30), TopicID: 102})
	if _, err := svc.ChangeBooking(ctx, 3, b.ID, ChangeInput{TopicID: 101}); err != nil {
		t.Fatal(err)
	}
	// They ask for Algebra too? They have it. Geometry they may ask again.
	if _, err := svc.Request(ctx, 12, RequestInput{TeacherID: 5, TopicID: 101}); code(err) != CodeRequested {
		t.Fatalf("asked for what they have: %v", err)
	}
	if _, err := svc.CancelBooking(ctx, 3, b.ID, "not needed"); err != nil {
		t.Fatal(err)
	}
	if bekHas(t, pool, "waiting", 102) != 1 || bekHas(t, pool, "waiting", 101) != 0 {
		t.Fatal("they wait for the wrong topic")
	}
	// Both asked for, and the booking goes from one to the other: the first
	// waits again, the second is the place.
	if _, err := svc.Request(ctx, 12, RequestInput{TeacherID: 5, TopicID: 101}); err != nil {
		t.Fatal(err)
	}
	b = mustBook(t, svc, 3, BookInput{Key: key(2), StudentIDs: []int32{12}, StartsAt: dec(8, 16, 30), TopicID: 102})
	if b, err := svc.ChangeBooking(ctx, 3, b.ID, ChangeInput{TopicID: 101}); err != nil || len(b.Students) != 1 || b.Students[0].Status != StatusBooked {
		t.Fatalf("to the other: %+v %v", b, err)
	}
	if bekHas(t, pool, "waiting", 102) != 1 || bekHas(t, pool, "booked", 101) != 1 || bekHas(t, pool, "waiting", 101) != 0 {
		t.Fatal("one place and one request")
	}
	oneEach(t, pool)
}

// Finding 4: whatever time the sheet offers to move to can be had.
func TestOfferedTimesCanBeHad(t *testing.T) {
	for name, book := range map[string]func(t *testing.T, svc *Service, pool *pgxpool.Pool) Booking{
		"its own session": func(t *testing.T, svc *Service, _ *pgxpool.Pool) Booking {
			return mustBook(t, svc, 3, BookInput{Key: key(1), StudentIDs: []int32{12}, StartsAt: dec(8, 16, 30), TopicID: 101})
		},
		"one the support teacher planned, for 45 minutes": func(t *testing.T, svc *Service, _ *pgxpool.Pool) Booking {
			r, err := svc.Plan(t.Context(), 5, PlanInput{TopicID: 101, StartsAt: dec(8, 16, 30), Minutes: 45, Open: true})
			if err != nil {
				t.Fatal(err)
			}
			return mustBook(t, svc, 3, BookInput{Key: key(1), StudentIDs: []int32{12}, SessionID: r.Session})
		},
		"others are in it, and the topic's length changed": func(t *testing.T, svc *Service, pool *pgxpool.Pool) Booking {
			b := mustBook(t, svc, 3, BookInput{Key: key(1), StudentIDs: []int32{12}, StartsAt: dec(8, 16, 30), TopicID: 101})
			mustBook(t, svc, 8, BookInput{Key: key(2), StudentIDs: []int32{14}, SessionID: b.SessionID})
			exec(t, pool, `UPDATE support_topics SET minutes = 30 WHERE id = 101`)
			return b
		},
	} {
		t.Run(name, func(t *testing.T) {
			svc, pool, _ := bookingSetup(t)
			b := book(t, svc, pool)
			o, err := svc.BookOptions(t.Context(), 3, OptionsInput{BookingID: b.ID})
			if err != nil || len(o.Slots) < 10 {
				t.Fatalf("offered: %d %v", len(o.Slots), err)
			}
			tables := []string{"support_sessions", "support_bookings", "support_requests"}
			for _, name := range tables {
				exec(t, pool, `CREATE TABLE keep_`+name+` AS SELECT * FROM `+name)
			}
			for _, s := range o.Slots {
				if !s.Suits || s.StartsAt.Equal(b.StartsAt) {
					continue
				}
				if _, err := svc.ChangeBooking(t.Context(), 3, b.ID, ChangeInput{StartsAt: &s.StartsAt}); err != nil {
					t.Errorf("%s was offered: %v", s.StartsAt.Format("Mon 15:04"), err)
				}
				exec(t, pool, `DELETE FROM support_requests; DELETE FROM support_bookings; DELETE FROM support_sessions`)
				for _, name := range tables {
					exec(t, pool, `INSERT INTO `+name+` SELECT * FROM keep_`+name)
				}
			}
		})
	}
}

// Finding 3: an extra lesson on a day that isn't one of the student's is
// never passed over in silence.
func TestExtraLessons(t *testing.T) {
	svc, pool, _ := bookingSetup(t)
	ctx := t.Context()
	in := BookInput{Key: key(1), StudentIDs: []int32{12}, StartsAt: dec(10, 16, 0), TopicID: 101}
	b := mustBook(t, svc, 3, in)
	// HolliHop has an extra lesson of Math A on Thursday the 10th, an item of
	// its own; Bek comes on Mondays and Wednesdays.
	exec(t, pool, `INSERT INTO schedule_items (id, group_id, begin_date, end_date, begin_time, end_time, weekdays, classroom, teacher_ids)
			VALUES (21, 7, '2026-12-10', '2026-12-10', '15:00', '16:30', 8, '', '{3}');
		INSERT INTO lesson_days (group_id, date, minutes, schedule_item_ids) VALUES (7, '2026-12-09', 120, '{1}'), (7, '2026-12-10', 90, '{21}'), (17, '2026-12-22', 90, '{11}')`)
	if b, _ = svc.Booking(ctx, 3, b.ID); b.Problem == nil || b.Problem.Code != ProblemLesson || b.Problem.Message != "Bek Aliyev may have Math A then." {
		t.Fatalf("nothing is said: %+v", b.Problem)
	}
	if n, err := svc.TellProblems(ctx); err != nil || n != 1 {
		t.Fatalf("told: %d %v", n, err)
	}
	o, err := svc.BookOptions(ctx, 3, OptionsInput{BookingID: b.ID})
	if err != nil {
		t.Fatal(err)
	}
	if s := slotAt(o.Slots, dec(10, 15, 15)); s == nil || s.Suits {
		t.Fatalf("offered as free: %+v", s)
	}
	if s := slotAt(o.Slots, dec(10, 17, 0)); s == nil || !s.Suits {
		t.Fatalf("after it: %+v", s)
	}
}

// Finding 6: every booking to come, however many are past, and those in
// pages.
func TestManyBookings(t *testing.T) {
	svc, pool, _ := bookingSetup(t)
	ctx := t.Context()
	b := mustBook(t, svc, 3, BookInput{Key: key(1), StudentIDs: []int32{11}, StartsAt: dec(8, 16, 30), TopicID: 101})
	exec(t, pool, `WITH s AS (INSERT INTO support_sessions (teacher_id, topic_id, starts_at, ends_at, capacity, status, booked)
			SELECT 5, 101, '2026-12-01 10:00Z'::timestamptz - i * interval '4 hours', '2026-12-01 11:00Z'::timestamptz - i * interval '4 hours', 5, 'done', true
			FROM generate_series(1, 310) i RETURNING id)
		INSERT INTO support_bookings (key, teacher_id, session_id) SELECT gen_random_uuid(), 3, id FROM s`)
	l, err := svc.Bookings(ctx, 3, 0, 0)
	if err != nil || len(l.Coming) != 1 || l.Coming[0].ID != b.ID {
		t.Fatalf("coming: %d %v", len(l.Coming), err)
	}
	if p, err := svc.Planner(ctx, 5); err != nil || len(p.Sessions) != 1 {
		t.Fatalf("the planner: %d %v", len(p.Sessions), err)
	}
	var last time.Time
	seen := 0
	for offset := 0; ; offset += 100 {
		l, err := svc.Bookings(ctx, 3, offset, 100)
		if err != nil || len(l.Coming) != 1 {
			t.Fatalf("page: %v", err)
		}
		for _, b := range l.Past {
			if seen++; seen > 1 && !b.StartsAt.Before(last) {
				t.Fatal("not the latest first")
			}
			last = b.StartsAt
		}
		if len(l.Past) < 100 {
			break
		}
		if l.PastTotal != 310 {
			t.Fatalf("total: %d", l.PastTotal)
		}
	}
	if seen != 310 {
		t.Fatalf("seen: %d", seen)
	}
}

// Everybody does everything at once: nothing but a refusal or a "try again"
// comes back, and the rules hold after it.
func TestEverythingAtOnce(t *testing.T) {
	svc, pool, _ := bookingSetup(t)
	ctx := t.Context()
	exec(t, pool, `INSERT INTO support_hours (teacher_id, weekday, starts, ends) SELECT 5, d, '10:00', '20:00' FROM unnest('{1,3,5,6}'::int[]) d`)
	var wg sync.WaitGroup
	for w := range 8 {
		r := rand.New(rand.NewPCG(uint64(w), 7)) //nolint:gosec // a test's
		wg.Go(func() {
			teacher := []int32{3, 8}[w%2]
			mine := map[int32][]int32{3: {11, 12}, 8: {11, 14}}[teacher]
			for n := range 40 {
				at := dec(8+r.IntN(4), 14+r.IntN(4), 30*r.IntN(2))
				topic := int64(101 + r.IntN(2))
				var err error
				list, _ := svc.Bookings(ctx, teacher, 0, 0)
				var b Booking
				if len(list.Coming) > 0 {
					b = list.Coming[r.IntN(len(list.Coming))]
				}
				one := mine[r.IntN(2)]
				switch op := r.IntN(10); {
				case op < 2 || b.ID == "":
					_, _, err = svc.Book(ctx, teacher, BookInput{Key: key(w*1000 + n), StudentIDs: mine[:1+r.IntN(2)], StartsAt: at, TopicID: topic})
				case op < 4:
					_, err = svc.Request(ctx, one, RequestInput{TeacherID: 5, TopicID: topic})
				case op < 5:
					_, err = svc.ChangeBooking(ctx, teacher, b.ID, ChangeInput{StartsAt: &at})
				case op < 6:
					_, err = svc.ChangeBooking(ctx, teacher, b.ID, ChangeInput{TopicID: topic, StudentIDs: &mine})
				case op < 7:
					_, err = svc.CancelBooking(ctx, teacher, b.ID, "x")
				case op < 8:
					_, err = svc.CancelSession(ctx, 5, b.SessionID, "")
				case op < 9:
					_, err = svc.Plan(ctx, 5, PlanInput{TopicID: topic, StartsAt: at, Open: true})
				default:
					if v, _ := svc.StudentView(ctx, one); len(v.Requests) > 0 {
						_, err = svc.Cancel(ctx, one, v.Requests[0].ID, "")
					}
				}
				var slot *SlotError
				var full *FullError
				if err != nil && code(err) == "" && !isInput(err) && !errors.As(err, &slot) && !errors.As(err, &full) &&
					!errors.Is(err, ErrNotFound) && !errors.Is(err, postgres.ErrBusy) {
					t.Errorf("%v", err)
				}
			}
		})
	}
	wg.Wait()
	oneEach(t, pool)
	for what, sql := range map[string]string{
		"two sessions at one time": `SELECT count(*) FROM support_sessions a JOIN support_sessions b ON a.id < b.id AND a.teacher_id = b.teacher_id AND a.starts_at < b.ends_at AND b.starts_at < a.ends_at
			WHERE a.status = 'scheduled' AND b.status = 'scheduled'`,
		"a student in two places": `SELECT count(*) FROM support_requests a JOIN support_requests b ON a.id < b.id AND a.student_client_id = b.student_client_id
			JOIN support_sessions x ON x.id = a.session_id JOIN support_sessions y ON y.id = b.session_id AND x.starts_at < y.ends_at AND y.starts_at < x.ends_at
			WHERE a.status = 'booked' AND b.status = 'booked'`,
		"too many in a session":     `SELECT count(*) FROM support_sessions s WHERE capacity < (SELECT count(*) FROM support_requests r WHERE r.session_id = s.id AND r.status = 'booked')`,
		"a booking with nobody":     `SELECT count(*) FROM support_bookings b WHERE cancelled_at IS NULL AND NOT EXISTS (SELECT 1 FROM support_requests r WHERE r.booking_id = b.id AND r.status = 'booked')`,
		"a place for another topic": `SELECT count(*) FROM support_requests r JOIN support_sessions s ON s.id = r.session_id WHERE r.status = 'booked' AND r.topic_id <> s.topic_id`,
	} {
		if n := count(t, pool, sql); n != 0 {
			t.Errorf("%s: %d", what, n)
		}
	}
}

// The second pass: a possible clash the teacher hasn't seen is told, though
// they booked in spite of another; each new lesson once.
func TestEachNewPossibleClashIsTold(t *testing.T) {
	svc, pool, _ := bookingSetup(t)
	ctx := t.Context()
	extra := func(id, group int, from, to string) {
		exec(t, pool, fmt.Sprintf(`INSERT INTO schedule_items (id, group_id, begin_date, end_date, begin_time, end_time, weekdays, classroom, teacher_ids)
			VALUES (%d, %d, '2026-12-10', '2026-12-10', '%s', '%s', 8, '', '{4}')`, id, group, from, to))
	}
	tell := func(want int) {
		t.Helper()
		if n, err := svc.TellProblems(ctx); err != nil || n != want {
			t.Fatalf("told %d, want %d: %v", n, want, err)
		}
	}
	exec(t, pool, `UPDATE enrollments SET weekdays = 2 WHERE group_id = 17; INSERT INTO enrollments (group_id, student_client_id, weekdays) VALUES (17, 12, 2)`)
	extra(21, 7, "16:00", "17:00")
	b := mustBook(t, svc, 3, BookInput{Key: key(1), StudentIDs: []int32{11, 12}, StartsAt: dec(10, 16, 0), TopicID: 101})
	tell(0) // they saw it
	extra(22, 17, "16:30", "17:30")
	if b, _ = svc.Booking(ctx, 3, b.ID); b.Problem == nil || b.Problem.Sure || len(b.Problem.Students) != 2 {
		t.Fatalf("the second: %+v", b.Problem)
	}
	tell(1)
	tell(0)
	if m := last(told(t, pool, "teacher", 3)); !strings.Contains(m, "2 students may have a lesson then.") {
		t.Fatalf("Sarvar: %s", m)
	}
	// A third, and the second goes: only the third is told, once.
	extra(23, 17, "16:15", "16:45")
	tell(1)
	exec(t, pool, `DELETE FROM schedule_items WHERE id = 22`)
	tell(0)
	// The same for lessons that are surely theirs: the next one is told too.
	exec(t, pool, `UPDATE enrollments SET weekdays = 0 WHERE group_id = 17`)
	tell(1)
	exec(t, pool, `UPDATE enrollments SET weekdays = 0 WHERE group_id = 7`)
	tell(1)
	tell(0)
}

func TestPastTotalOnAnyPage(t *testing.T) {
	svc, pool, _ := bookingSetup(t)
	exec(t, pool, `WITH s AS (INSERT INTO support_sessions (teacher_id, topic_id, starts_at, ends_at, capacity, status)
			SELECT 5, 101, '2026-12-01 10:00Z'::timestamptz - i * interval '4 hours', '2026-12-01 11:00Z'::timestamptz - i * interval '4 hours', 5, 'done'
			FROM generate_series(1, 5) i RETURNING id)
		INSERT INTO support_bookings (key, teacher_id, session_id) SELECT gen_random_uuid(), 3, id FROM s`)
	for _, offset := range []int{0, 4, 5, 100} {
		if l, err := svc.Bookings(t.Context(), 3, offset, 2); err != nil || l.PastTotal != 5 || len(l.Past) != min(2, max(0, 5-offset)) {
			t.Errorf("from %d: %d of %d %v", offset, len(l.Past), l.PastTotal, err)
		}
	}
}

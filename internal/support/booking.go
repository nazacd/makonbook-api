package support

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/postgres"
	"github.com/nazacd/makonbook-api/internal/support/supportdb"
)

// A teacher books a support session for their own students with the support
// teacher attached to them (spec 36.7). It stands at once. The session is an
// ordinary one and each student has an ordinary request in it; the booking
// says who brought them, and keeps the note for the support teacher.
//
// Every change holds the people first (people.HoldTeacher, the smaller id
// first), then locks the support teachers' records, the students, the
// session, and its requests, in that order.

const (
	maxBooked    = 50 // students in one booking, as seats in a session
	writtenMin   = 3  // a topic in the teacher's own words
	writtenSeats = 10
	writtenMins  = 60
	recentTopics = 3
	studentLock  = 0x73757070 // the students' advisory locks ("supp")
)

// The statuses of a booking.
const (
	BookingBooked    = "booked"
	BookingHeld      = "held"
	BookingCancelled = "cancelled"
)

// Who cancelled a booking.
const (
	byStudent = "student"
	bySupport = "support_teacher"
	byBooker  = "teacher"
	byOffice  = "office"
)

// What more is known of a cancelled request (support_requests.cancel_detail).
const (
	detailBooker  = "booker"  // the teacher who booked took it back
	detailSession = "session" // the whole session was cancelled, or the last of the booking taken out
)

// More codes of StateError; the first two are the reasons in Options too.
const (
	CodeNoSupport    = "no_support_teacher"    // nobody is attached to the teacher
	CodeNotAvailable = "support_not_available" // the attached one is off
	CodeFull         = "support_full"          // fewer places than students
	CodeSlotTaken    = "support_slot_taken"
	CodeBusy         = "support_students_busy"
)

// Why a teacher can't book now.
const (
	whyOff     = "support_off"
	whyNoHours = "no_hours"
	whyNoTime  = "no_free_time"
)

const noSupportText = "You don't have a support teacher yet. Please ask the office."

// FullError is a session with fewer places than the students to join it.
type FullError struct{ Places int }

func (e *FullError) Error() string {
	switch e.Places {
	case 0:
		return "This session is full. Please choose another time."
	case 1:
		return "This session has 1 place left. Please choose fewer students or another time."
	}
	return fmt.Sprintf("This session has %d places left. Please choose fewer students or another time.", e.Places)
}

// BookInput is a booking to make.
type BookInput struct {
	Key        string    `json:"key"`
	StudentIDs []int32   `json:"student_ids"`
	StartsAt   time.Time `json:"starts_at"`
	SessionID  string    `json:"session_id"` // join this planned session instead
	TopicID    int64     `json:"topic_id"`
	TopicText  string    `json:"topic_text"`
	Subject    string    `json:"subject"` // with topic_text
	Note       string    `json:"note"`
	OnlyMine   bool      `json:"only_mine"`
}

// ChangeInput is what changes in a booking; nil and zero stay.
type ChangeInput struct {
	StudentIDs *[]int32   `json:"student_ids"`
	StartsAt   *time.Time `json:"starts_at"`
	SessionID  string     `json:"session_id"`
	TopicID    int64      `json:"topic_id"`
	TopicText  string     `json:"topic_text"`
	Subject    string     `json:"subject"`
	Note       *string    `json:"note"`
	OnlyMine   *bool      `json:"only_mine"`
	Reason     string     `json:"reason"` // told to the students left out
}

// notice is how long before a session its bookings and joins close.
func notice(hours int16) time.Duration { return time.Duration(hours) * time.Hour }

// holdAll holds teachers, the smaller id first. Someone joined to their
// HolliHop card at this moment, or gone: ErrBusy, and it works the next time.
func holdAll(ctx context.Context, tx pgx.Tx, ids ...int32) error {
	slices.Sort(ids)
	for _, id := range slices.Compact(ids) {
		if held, err := people.HoldTeacher(ctx, tx, id); errors.Is(err, people.ErrNotFound) || (err == nil && held != id) {
			return postgres.ErrBusy
		} else if err != nil {
			return err
		}
	}
	return nil
}

func lockStudents(ctx context.Context, q *supportdb.Queries, ids []int32) error {
	ids = slices.Sorted(slices.Values(ids))
	for _, id := range ids {
		if err := q.LockStudent(ctx, supportdb.LockStudentParams{Space: studentLock, StudentClientID: id}); err != nil {
			return err
		}
	}
	return nil
}

// attachedTo is the support teacher of a teacher (*StateError for none).
func attachedTo(ctx context.Context, q *supportdb.Queries, teacher int32) (int32, error) {
	id, err := q.AttachedTo(ctx, teacher)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, &StateError{CodeNoSupport, noSupportText}
	}
	return id, err
}

// givesNow: the support teacher works and is on.
func givesNow(t supportdb.GetSupportTeacherRow) bool { return t.Employed && t.Active && !t.Ended }

func offText(t supportdb.GetSupportTeacherRow) string {
	return name(t.FirstName, t.LastName) + " doesn't give support lessons now. Please ask the office."
}

// lockSupports locks support teachers' records and reads the one to book
// with, who must be on.
func lockSupports(ctx context.Context, q *supportdb.Queries, with int32, others ...int32) (supportdb.GetSupportTeacherRow, error) {
	ids := append(others, with)
	slices.Sort(ids)
	for _, id := range slices.Compact(ids) {
		if _, err := q.LockSupportTeacher(ctx, id); err != nil {
			return supportdb.GetSupportTeacherRow{}, err
		}
	}
	t, err := q.GetSupportTeacher(ctx, with)
	if err == nil && !givesNow(t) {
		err = &StateError{CodeNotAvailable, offText(t)}
	}
	return t, err
}

// chosen checks a list of students' ids: some, each once.
func chosen(in []int32) ([]int32, error) {
	out := []int32{}
	for _, id := range in {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return nil, &InputError{"choose at least one student"}
	}
	if len(out) > maxBooked {
		return nil, &InputError{fmt.Sprintf("%d students at most", maxBooked)}
	}
	return out, nil
}

func (s *Service) ownStudents(ctx context.Context, q *supportdb.Queries, teacher int32) ([]supportdb.OwnStudentsRow, error) {
	return q.OwnStudents(ctx, supportdb.OwnStudentsParams{Today: s.today(), TeacherID: teacher})
}

// areOwn: every student is in one of the teacher's groups now.
func areOwn(own []supportdb.OwnStudentsRow, students []int32) error {
	for _, id := range students {
		if !slices.ContainsFunc(own, func(r supportdb.OwnStudentsRow) bool { return r.StudentClientID == id }) {
			return &InputError{"you can book for the students of your own groups"}
		}
	}
	return nil
}

func studentNames(ctx context.Context, q *supportdb.Queries, ids []int32) (map[int32]string, error) {
	rows, err := q.Names(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := map[int32]string{}
	for _, r := range rows {
		out[r.ClientID] = name(r.FirstName, r.LastName)
	}
	return out, nil
}

// bookTopic finds the topic of a booking: one of the list, or the teacher's
// own words, which are kept as a topic nobody else chooses from. subject is
// the one the group says ("": not known).
func bookTopic(ctx context.Context, q *supportdb.Queries, t supportdb.GetSupportTeacherRow, id int64, text, subject, guess string) (supportdb.GetTopicRow, error) {
	var none supportdb.GetTopicRow
	if id != 0 {
		topic, err := q.GetTopic(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !topic.Active && !topic.Written) {
			return none, &InputError{"choose one of the topics"}
		}
		if err == nil && !teaches(t.Subjects, topic.Subject) {
			return none, &InputError{"your support teacher doesn't give lessons in that subject"}
		}
		return topic, err
	}
	text = strings.Join(strings.Fields(text), " ")
	if n := utf8.RuneCountInString(text); n < writtenMin || n > topicNameMax {
		return none, &InputError{fmt.Sprintf("choose a topic, or write it in %d to %d characters", writtenMin, topicNameMax)}
	}
	switch {
	case subject != "":
	case len(t.Subjects) == 1:
		subject = t.Subjects[0]
	default:
		subject = guess
	}
	if subject != "english" && subject != "math" {
		return none, &InputError{"choose the subject: english or math"}
	}
	if !teaches(t.Subjects, subject) {
		return none, &InputError{"your support teacher doesn't give lessons in that subject"}
	}
	if topic, err := q.TopicByName(ctx, supportdb.TopicByNameParams{Subject: subject, Name: text}); err == nil {
		return supportdb.GetTopicRow(topic), nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return none, err
	}
	if err := q.WriteTopic(ctx, supportdb.WriteTopicParams{Subject: subject, Name: text, Minutes: writtenMins, Capacity: writtenSeats}); err != nil {
		return none, err
	}
	topic, err := q.TopicByName(ctx, supportdb.TopicByNameParams{Subject: subject, Name: text})
	return supportdb.GetTopicRow(topic), err
}

// topicLength is how long a session is: as its topic says, and always
// writtenMins for one in the teacher's own words (id 0), whatever topic has
// that name, so the times they were shown hold.
func topicLength(id int64, topic supportdb.GetTopicRow) time.Duration {
	if id == 0 {
		return writtenMins * time.Minute
	}
	return time.Duration(topic.Minutes) * time.Minute
}

// subjectOf is the subject the names of the students' groups say, "" when
// they say different ones or none.
func subjectOf(own []supportdb.OwnStudentsRow, students []int32) string {
	subject := ""
	for _, r := range own {
		if !slices.Contains(students, r.StudentClientID) {
			continue
		}
		g := groupSubject(r.GroupName)
		if g == "" || (subject != "" && g != subject) {
			return ""
		}
		subject = g
	}
	return subject
}

// checkStart: a booking starts after the support teacher's notice, so its
// students can still cancel, and within the days teachers book.
func (s *Service) checkStart(start time.Time, t supportdb.GetSupportTeacherRow) error {
	now := s.now()
	if !start.After(now.Add(notice(t.NoticeHours))) {
		if t.NoticeHours == 0 {
			return &InputError{"this time has passed: choose a later one"}
		}
		return &InputError{fmt.Sprintf("choose a time more than %s from now, so the students can still cancel", hoursText(t.NoticeHours))}
	}
	if !start.Before(s.bookUntil()) {
		return &InputError{fmt.Sprintf("choose a time in the next %d days", bookDays)}
	}
	return nil
}

func hoursText(h int16) string {
	if h == 1 {
		return "1 hour"
	}
	return fmt.Sprintf("%d hours", h)
}

// bookUntil is the midnight teachers book before.
func (s *Service) bookUntil() time.Time { return s.at(s.today().Time.AddDate(0, 0, bookDays), 0) }

// Book books a session for a teacher's students, or their places in a
// planned one. again: this key booked before, and that booking is answered.
func (s *Service) Book(ctx context.Context, teacher int32, in BookInput) (out Booking, again bool, err error) {
	key, ok := parseUUID(in.Key)
	if !ok {
		return Booking{}, false, &InputError{"key is a UUID made by the app"}
	}
	note, err := trimmed(in.Note, noteMax, "the note")
	if err != nil {
		return Booking{}, false, err
	}
	students, err := chosen(in.StudentIDs)
	if err != nil {
		return Booking{}, false, err
	}
	var id pgtype.UUID
	err = postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		again = false
		before := func() (bool, error) {
			var err error
			id, err = q.BookingByKey(ctx, supportdb.BookingByKeyParams{TeacherID: teacher, Key: key})
			if errors.Is(err, pgx.ErrNoRows) {
				return false, nil
			}
			again = err == nil
			return again, err
		}
		if done, err := before(); done || err != nil {
			return err
		}
		support, err := attachedTo(ctx, q, teacher)
		if err != nil {
			return err
		}
		if err := holdAll(ctx, tx, teacher, support); err != nil {
			return err
		}
		t, err := lockSupports(ctx, q, support)
		if err != nil {
			return err
		}
		if done, err := before(); done || err != nil { // the same one at the same moment
			return err
		}
		own, err := s.ownStudents(ctx, q, teacher)
		if err != nil {
			return err
		}
		if err := areOwn(own, students); err != nil {
			return err
		}
		if err := lockStudents(ctx, q, students); err != nil {
			return err
		}
		if in.SessionID != "" {
			in.OnlyMine = false // others are in it
		}
		p := placing{t: t, students: students, onlyMine: in.OnlyMine}
		if in.SessionID != "" {
			p.join = in.SessionID
		} else {
			topic, err := bookTopic(ctx, q, t, in.TopicID, in.TopicText, in.Subject, subjectOf(own, students))
			if err != nil {
				return err
			}
			p.topic, p.start = topic, in.StartsAt.Truncate(time.Minute)
			p.end = p.start.Add(topicLength(in.TopicID, topic))
			if err := s.checkStart(p.start, t); err != nil {
				return err
			}
		}
		session, err := s.place(ctx, q, &p, leaving{})
		if err != nil {
			return err
		}
		if id, err = q.InsertBooking(ctx, supportdb.InsertBookingParams{Key: key, TeacherID: teacher, SessionID: session.ID,
			OnlyMine: in.OnlyMine, MaybeKnown: p.maybe, Note: note}); err != nil {
			return err
		}
		booker, err := bookerName(ctx, q, id, session.ID)
		if err != nil {
			return err
		}
		for _, student := range students {
			if err := s.seat(ctx, q, student, supportdb.BookingStudentsRow{}, id, session); err != nil {
				return err
			}
			if err := s.tellBooked(ctx, q, student, booker, session, t); err != nil {
				return err
			}
		}
		if err := s.fill(ctx, q, session, t, p.join == "" && !in.OnlyMine); err != nil {
			return err
		}
		return s.notify(ctx, q, "teacher", support, "Booked by "+booker+": "+session.TopicName,
			s.when(session.StartsAt.Time)+", "+listNames(p.names, students)+noteText(note))
	})
	if err != nil {
		return Booking{}, false, err
	}
	out, err = s.booking(ctx, id)
	return out, again, err
}

// placing is where a booking goes.
type placing struct {
	t        supportdb.GetSupportTeacherRow
	students []int32
	names    map[int32]string
	join     string // a planned session, or a new one:
	topic    supportdb.GetTopicRow
	start    time.Time
	end      time.Time
	onlyMine bool
	maybe    []string // place says so: the lessons students may have then
}

// place finds or makes the session of a booking, with places for its
// students, none of them busy then.
func (s *Service) place(ctx context.Context, q *supportdb.Queries, p *placing, but leaving) (supportdb.GetSessionRow, error) {
	var none supportdb.GetSessionRow
	var err error
	if p.names, err = studentNames(ctx, q, p.students); err != nil {
		return none, err
	}
	var target supportdb.GetSessionRow
	if p.join != "" {
		if target, err = s.sessionFor(ctx, q, p.t.TeacherID, p.join, nil); err != nil {
			return none, err
		}
		if target.ID == but.students || target.Status != SessionScheduled || !target.Open ||
			!target.StartsAt.Time.After(s.now().Add(notice(p.t.NoticeHours))) {
			return none, &StateError{CodeClosed, "This session takes nobody more. Please choose another time."}
		}
		p.start, p.end = target.StartsAt.Time, target.EndsAt.Time
		taken, err := q.SessionTaken(ctx, target.ID)
		if err != nil {
			return none, err
		}
		if places := int(target.Capacity) - int(taken); places < len(p.students) {
			return none, &FullError{Places: max(places, 0)}
		}
	}
	c, err := s.bookCalendar(ctx, q, p.t.TeacherID, p.students, p.end)
	if err != nil {
		return none, err
	}
	after := s.now().Add(notice(p.t.NoticeHours))
	p.maybe = lessonKeys(c.perhaps(p.students, p.start, p.end, p.names, but.students))
	if p.join != "" {
		if clashes := c.clashes(p.students, p.start, p.end, p.names, but.students); len(clashes) > 0 {
			return none, &SlotError{Message: clashText(clashes) + " Please choose another time.", Clashes: clashes,
				Nearest: c.nearest(p.t.TeacherID, int(p.end.Sub(p.start)/time.Minute), after, p.start, p.students, but)}
		}
		return target, nil
	}
	if err := c.check(p.t.TeacherID, p.start, p.end, after, p.students, p.names, but); err != nil {
		return none, err
	}
	id, err := q.InsertSession(ctx, supportdb.InsertSessionParams{TeacherID: p.t.TeacherID, TopicID: p.topic.ID, StartsAt: ts(p.start), EndsAt: ts(p.end),
		Capacity: seats(p.topic.Capacity, len(p.students)), Room: p.t.Room, MeetingLink: p.t.MeetingLink, Open: !p.onlyMine, Booked: true})
	if err != nil {
		return none, err
	}
	return q.GetSession(ctx, id)
}

// seats: the topic's, or more when more are booked.
func seats(topic int16, booked int) int16 { return max(topic, int16(min(booked, maxBooked))) } //nolint:gosec // 50 at most

// bookCalendar is the calendar of the days teachers book, and until a
// session that ends later.
func (s *Service) bookCalendar(ctx context.Context, q *supportdb.Queries, support int32, students []int32, end time.Time) (*calendar, error) {
	until := s.bookUntil()
	if end.After(until) {
		until = end
	}
	return s.calendar(ctx, q, []int32{support}, students, s.now(), until)
}

// seat is the one way a student gets a place of a booking in its session. A
// student doesn't wait for a topic they have a place for: their own request
// that waits for it with this support teacher becomes the place. Else it is
// the place they had in the booking (had), or a new one.
//
// When both are there, what they had goes: a request of theirs for another
// topic waits for that again, and a place only the teacher booked is no more.
func (s *Service) seat(ctx context.Context, q *supportdb.Queries, student int32, had supportdb.BookingStudentsRow, booking pgtype.UUID, session supportdb.GetSessionRow) error {
	row := had.ID
	waiting, err := q.WaitingRequestOf(ctx, supportdb.WaitingRequestOfParams{StudentClientID: student, TeacherID: session.TeacherID, TopicID: session.TopicID})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err == nil && waiting != row {
		if row.Valid && had.Status != StatusCancelled {
			if err := s.letGo(ctx, q, had); err != nil {
				return err
			}
		}
		row = waiting
	}
	if !row.Valid {
		return q.InsertBooked(ctx, supportdb.InsertBookedParams{StudentClientID: student, TeacherID: session.TeacherID, TopicID: session.TopicID,
			SessionID: session.ID, BookingID: booking})
	}
	return q.PlaceRequest(ctx, supportdb.PlaceRequestParams{ID: row, SessionID: session.ID, BookingID: booking, TeacherID: session.TeacherID, TopicID: session.TopicID})
}

// letGo takes a place out of a booking without a word to anybody: the
// student has another.
func (s *Service) letGo(ctx context.Context, q *supportdb.Queries, had supportdb.BookingStudentsRow) error {
	waits, err := q.CanWait(ctx, supportdb.CanWaitParams{ID: had.ID, Now: ts(s.now())})
	if err != nil {
		return err
	}
	if waits {
		return q.BackToWaiting(ctx, supportdb.BackToWaitingParams{ID: had.ID, LetGo: true})
	}
	return q.DeleteRequest(ctx, had.ID)
}

// fill lets the students who wait for a topic into its new session, as a
// session the support teacher plans does.
func (s *Service) fill(ctx context.Context, q *supportdb.Queries, session supportdb.GetSessionRow, t supportdb.GetSupportTeacherRow, open bool) error {
	if !open {
		return nil
	}
	taken, err := q.SessionTaken(ctx, session.ID)
	if err != nil {
		return err
	}
	_, _, err = s.joinWaiting(ctx, q, session, t, int(session.Capacity)-int(taken))
	return err
}

// bookerName is the name of the teacher who made a booking.
func bookerName(ctx context.Context, q *supportdb.Queries, booking, session pgtype.UUID) (string, error) {
	rows, err := q.BookingsIn(ctx, []pgtype.UUID{session})
	if err != nil {
		return "", err
	}
	for _, r := range rows {
		if r.ID == booking {
			return name(r.FirstName, r.LastName), nil
		}
	}
	return "", ErrNotFound
}

// What people are told ---------------------------------------------------------------

func (s *Service) tellBooked(ctx context.Context, q *supportdb.Queries, student int32, booker string, session supportdb.GetSessionRow, t supportdb.GetSupportTeacherRow) error {
	return s.notify(ctx, q, "student", student, "Support lesson booked: "+session.TopicName,
		s.when(session.StartsAt.Time)+" with "+name(t.FirstName, t.LastName)+where(session.Room, session.MeetingLink)+
			". Booked by "+booker+". "+s.cantCome(session.StartsAt.Time, t.NoticeHours))
}

// cantCome is what a student does who can't come.
func (s *Service) cantCome(start time.Time, hours int16) string {
	until := start.Add(-notice(hours))
	if !s.now().Before(until) {
		return "Can't come? Tell your support teacher."
	}
	return "Can't come? Cancel in the app before " + s.when(until) + "."
}

// tellBooker tells the teacher who booked; the link opens the booking.
func (s *Service) tellBooker(ctx context.Context, q *supportdb.Queries, teacher int32, booking pgtype.UUID, title, body string) error {
	return q.Notify(ctx, supportdb.NotifyParams{PersonKind: "teacher", PersonID: teacher, Title: title, Body: body, Link: optText(bookingLink(booking))})
}

func bookingLink(id pgtype.UUID) string { return "/support-bookings/" + uuidString(id) }

// listNames: "Ali Valiyev, Bek Aliyev and 3 more".
func listNames(names map[int32]string, ids []int32) string {
	out := []string{}
	for _, id := range ids {
		out = append(out, names[id])
	}
	switch n := len(out); {
	case n > 3:
		return fmt.Sprintf("%s, %s and %d more", out[0], out[1], n-2)
	case n > 1:
		return strings.Join(out[:n-1], ", ") + " and " + out[n-1]
	}
	return strings.Join(out, "")
}

func noteText(note string) string {
	if note == "" {
		return ""
	}
	return ". Note: " + note
}

func reasonText(reason string) string {
	if reason == "" {
		return ""
	}
	return " Reason: " + strings.TrimRight(reason, ".") + "."
}

// Changing and cancelling --------------------------------------------------------------

// heldBooking is a booking locked to change, with its session and places.
type heldBooking struct {
	b       supportdb.SupportBooking
	session supportdb.GetSessionRow
	// rows is each student's place, the one that counts when they had more.
	rows map[int32]supportdb.BookingStudentsRow
	// here are those to come along when it moves, by name.
	here []int32
	// gone: cancelled by the support teacher or the office, to be booked again.
	gone   bool
	booker string
}

// lockBooking locks a teacher's booking. Whoever it concerns is held and
// locked before (with: the support teacher it moves to, 0 for the same).
func (s *Service) lockBooking(ctx context.Context, tx pgx.Tx, q *supportdb.Queries, teacher int32, id pgtype.UUID, with int32) (heldBooking, error) {
	var h heldBooking
	place, err := q.BookingPlace(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && place.TeacherID != teacher) {
		return h, ErrNotFound
	}
	if err != nil {
		return h, err
	}
	supports := []int32{place.SupportTeacherID}
	if with != 0 {
		supports = append(supports, with)
	}
	if err := holdAll(ctx, tx, append([]int32{teacher}, supports...)...); err != nil {
		return h, err
	}
	slices.Sort(supports)
	for _, sp := range slices.Compact(supports) {
		if _, err := q.LockSupportTeacher(ctx, sp); err != nil {
			return h, err
		}
	}
	if h.b, err = q.LockBooking(ctx, id); err != nil {
		return h, err
	}
	if h.b.SessionID != place.SessionID { // moved at this moment
		return h, postgres.ErrBusy
	}
	if h.session, err = q.GetSession(ctx, h.b.SessionID); err != nil {
		return h, err
	}
	if h.session.TeacherID != place.SupportTeacherID {
		return h, postgres.ErrBusy
	}
	if h.booker, err = bookerName(ctx, q, id, h.session.ID); err != nil {
		return h, err
	}
	rows, err := q.BookingStudents(ctx, []pgtype.UUID{id})
	if err != nil {
		return h, err
	}
	h.rows = map[int32]supportdb.BookingStudentsRow{}
	h.gone = h.b.CancelledAt.Valid || h.session.Status == SessionCancelled
	for _, r := range placesOf(rows) {
		h.rows[r.StudentClientID] = r
		if r.Status == StatusBooked || (h.gone && (r.Status == StatusWaiting || r.CancelDetail.String == detailSession)) {
			h.here = append(h.here, r.StudentClientID)
		}
	}
	return h, nil
}

// placesOf leaves each student's place that counts: one not cancelled, else
// the last.
func placesOf(rows []supportdb.BookingStudentsRow) []supportdb.BookingStudentsRow {
	out := []supportdb.BookingStudentsRow{}
	for _, r := range rows {
		i := slices.IndexFunc(out, func(o supportdb.BookingStudentsRow) bool { return o.StudentClientID == r.StudentClientID })
		switch {
		case i < 0:
			out = append(out, r)
		case out[i].Status == StatusCancelled:
			out[i] = r
		}
	}
	return out
}

// ChangeBooking moves a booking, changes its topic, students or note. A
// booking alone in a session made for it takes the session along; otherwise
// only its own students move, and the others stay. One the support teacher
// or the office cancelled is booked again so, for the same students.
func (s *Service) ChangeBooking(ctx context.Context, teacher int32, id string, in ChangeInput) (Booking, error) {
	bid, ok := parseUUID(id)
	if !ok {
		return Booking{}, ErrNotFound
	}
	reason, err := trimmed(in.Reason, reasonMax, "the reason")
	if err != nil {
		return Booking{}, err
	}
	if in.Note != nil {
		note, err := trimmed(*in.Note, noteMax, "the note")
		if err != nil {
			return Booking{}, err
		}
		in.Note = &note
	}
	err = postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		moving := in.StartsAt != nil || in.SessionID != ""
		var with int32
		if moving { // with the support teacher they have now
			var err error
			if with, err = attachedTo(ctx, q, teacher); err != nil {
				return err
			}
		}
		h, err := s.lockBooking(ctx, tx, q, teacher, bid, with)
		if err != nil {
			return err
		}
		if with == 0 {
			with = h.session.TeacherID
		}
		by := h.b.CancelledBy.String
		switch {
		case h.gone && (by == byStudent || by == byBooker || !moving):
			return &StateError{CodeClosed, "This booking is cancelled. Please make a new one."}
		case !h.gone && (h.session.Status != SessionScheduled || !s.now().Before(h.session.StartsAt.Time)):
			return &StateError{CodeClosed, "The lesson has begun or is over, so it can't be changed."}
		}
		return s.change(ctx, q, h, with, in, reason)
	})
	if err != nil {
		return Booking{}, err
	}
	return s.booking(ctx, bid)
}

// change is ChangeBooking with everything locked but the students.
func (s *Service) change(ctx context.Context, q *supportdb.Queries, h heldBooking, with int32, in ChangeInput, reason string) error {
	t, err := q.GetSupportTeacher(ctx, with)
	if err != nil {
		return err
	}
	wanted := h.here
	if in.StudentIDs != nil {
		if wanted, err = chosen(*in.StudentIDs); err != nil {
			return err
		}
	}
	if len(wanted) == 0 {
		return &InputError{"choose at least one student"}
	}
	added := slices.DeleteFunc(slices.Clone(wanted), func(id int32) bool { return slices.Contains(h.here, id) })
	left := slices.DeleteFunc(slices.Clone(h.here), func(id int32) bool { return slices.Contains(wanted, id) })
	stay := slices.DeleteFunc(slices.Clone(h.here), func(id int32) bool { return slices.Contains(left, id) })
	own, err := s.ownStudents(ctx, q, h.b.TeacherID)
	if err != nil {
		return err
	}
	if err := areOwn(own, added); err != nil {
		return err
	}
	if err := lockStudents(ctx, q, wanted); err != nil {
		return err
	}
	was := h.session
	topic, err := q.GetTopic(ctx, was.TopicID)
	if err != nil {
		return err
	}
	minutes := was.EndsAt.Time.Sub(was.StartsAt.Time)
	if in.TopicID != 0 || in.TopicText != "" {
		to, err := bookTopic(ctx, q, t, in.TopicID, in.TopicText, in.Subject, topic.Subject)
		if err != nil {
			return err
		}
		if to.ID != topic.ID || (in.TopicID == 0 && in.StartsAt != nil) {
			topic, minutes = to, topicLength(in.TopicID, to)
		}
	}
	if with != was.TeacherID && in.SessionID == "" && !teaches(t.Subjects, topic.Subject) {
		return &InputError{name(t.FirstName, t.LastName) + " doesn't give lessons in this subject: choose another topic"}
	}
	start := was.StartsAt.Time
	if in.StartsAt != nil {
		start = in.StartsAt.Truncate(time.Minute)
	}
	moves := h.gone || in.SessionID != "" || with != was.TeacherID || !start.Equal(was.StartsAt.Time)
	if (moves || len(added) > 0) && !givesNow(t) {
		return &StateError{CodeNotAvailable, offText(t)}
	}
	if in.SessionID == "" && (moves || len(added) > 0) {
		if err := s.checkStart(start, t); err != nil {
			return err
		}
	}
	if in.Note != nil {
		if err := q.NoteBooking(ctx, supportdb.NoteBookingParams{ID: h.b.ID, Note: *in.Note}); err != nil {
			return err
		}
	}
	for _, id := range left {
		if err := s.takeOut(ctx, q, h, id, reason); err != nil {
			return err
		}
	}
	shared := false
	if h.b.OnlyMine = h.b.OnlyMine && !was.Open; in.OnlyMine != nil && *in.OnlyMine != h.b.OnlyMine {
		h.b.OnlyMine, shared = *in.OnlyMine, true
	}
	now := was
	switch {
	case !moves && topic.ID == was.TopicID:
		if err = s.addTo(ctx, q, h, t, added); err == nil && shared {
			err = s.share(ctx, q, h, t)
		}
	default:
		now, err = s.move(ctx, q, h, t, topic, start, start.Add(minutes), wanted, in.SessionID)
		if err == nil && shared && now.ID == was.ID {
			along := h
			along.session = now
			err = s.share(ctx, q, along, t)
		}
	}
	if err != nil {
		return err
	}
	return s.tellChanged(ctx, q, h, t, now, stay, added, left, shared || (in.Note != nil && *in.Note != h.b.Note))
}

// takeOut cancels a student's place for the teacher who booked it; a request
// of the student's own waits again.
func (s *Service) takeOut(ctx context.Context, q *supportdb.Queries, h heldBooking, student int32, reason string) error {
	r := h.rows[student]
	if h.gone { // they know it is cancelled, and a request of their own waits already
		if r.Status == StatusWaiting {
			return q.BackToWaiting(ctx, supportdb.BackToWaitingParams{ID: r.ID, LetGo: true})
		}
		return q.CancelRequest(ctx, supportdb.CancelRequestParams{ID: r.ID, CancelledBy: optText("teacher"), CancelReason: reason, CancelDetail: optText(detailBooker)})
	}
	body := s.when(h.session.StartsAt.Time) + ": " + h.booker + " took you off it, so you don't need to come." + reasonText(reason)
	if waits, err := s.release(ctx, q, r.ID, supportdb.CancelRequestParams{CancelledBy: optText("teacher"),
		CancelReason: reason, CancelDetail: optText(detailBooker)}, true); err != nil {
		return err
	} else if waits {
		body += " Your own request waits for a new time."
	}
	return s.notify(ctx, q, "student", student, "Support lesson cancelled: "+h.session.TopicName, body)
}

// release takes a place out of its session. A request the student made waits
// for a new time again, for the topic they asked for, unless they have
// another open for it (CanWait); anything else is cancelled so. letGo: the
// booking has no part in it any more.
func (s *Service) release(ctx context.Context, q *supportdb.Queries, id pgtype.UUID, how supportdb.CancelRequestParams, letGo bool) (waits bool, err error) {
	if waits, err = q.CanWait(ctx, supportdb.CanWaitParams{ID: id, Now: ts(s.now())}); err != nil {
		return false, err
	}
	if waits {
		return true, q.BackToWaiting(ctx, supportdb.BackToWaitingParams{ID: id, LetGo: letGo})
	}
	how.ID = id
	return false, q.CancelRequest(ctx, how)
}

// addTo adds students to a booking's session where it is.
func (s *Service) addTo(ctx context.Context, q *supportdb.Queries, h heldBooking, t supportdb.GetSupportTeacherRow, added []int32) error {
	if len(added) == 0 {
		return nil
	}
	names, err := studentNames(ctx, q, added)
	if err != nil {
		return err
	}
	taken, err := q.SessionTaken(ctx, h.session.ID)
	if err != nil {
		return err
	}
	if need := int(taken) + len(added); need > int(h.session.Capacity) {
		if !h.session.Booked || need > maxBooked {
			return &FullError{Places: max(int(h.session.Capacity)-int(taken), 0)}
		}
		if err := q.SetCapacity(ctx, supportdb.SetCapacityParams{ID: h.session.ID, Capacity: int16(need)}); err != nil { //nolint:gosec // 50 at most
			return err
		}
	}
	start, end := h.session.StartsAt.Time, h.session.EndsAt.Time
	c, err := s.bookCalendar(ctx, q, t.TeacherID, append(slices.Clone(added), h.here...), end)
	if err != nil {
		return err
	}
	if err := q.SetMaybeKnown(ctx, supportdb.SetMaybeKnownParams{ID: h.b.ID, More: true, Known: lessonKeys(c.perhaps(added, start, end, names, pgtype.UUID{}))}); err != nil {
		return err
	}
	if clashes := c.clashes(added, start, end, names, pgtype.UUID{}); len(clashes) > 0 {
		return &SlotError{Message: clashText(clashes) + " Please choose another time.", Clashes: clashes,
			Nearest: c.nearest(t.TeacherID, int(end.Sub(start)/time.Minute), s.now().Add(notice(t.NoticeHours)), start,
				append(slices.Clone(added), h.here...), leaving{h.session.ID, h.session.ID})}
	}
	for _, id := range added {
		if err := s.seat(ctx, q, id, h.rows[id], h.b.ID, h.session); err != nil {
			return err
		}
	}
	return nil
}

// share opens a booking's session to others, or closes it to them. Those in
// it stay.
func (s *Service) share(ctx context.Context, q *supportdb.Queries, h heldBooking, t supportdb.GetSupportTeacherRow) error {
	in, err := q.BookingsIn(ctx, []pgtype.UUID{h.session.ID})
	if err != nil {
		return err
	}
	if h.b.OnlyMine && (!h.session.Booked || slices.ContainsFunc(in, func(b supportdb.BookingsInRow) bool { return b.ID != h.b.ID && !b.CancelledAt.Valid })) {
		return &InputError{"this lesson isn't only yours to close: choose another time to have your students alone"}
	}
	if err := q.SetOnlyMine(ctx, supportdb.SetOnlyMineParams{ID: h.b.ID, OnlyMine: h.b.OnlyMine}); err != nil {
		return err
	}
	if err := q.SetOpen(ctx, supportdb.SetOpenParams{ID: h.session.ID, Open: !h.b.OnlyMine}); err != nil {
		return err
	}
	return s.fill(ctx, q, h.session, t, !h.b.OnlyMine)
}

// ownSession: a booking alone in a session made for it takes the session
// along when it moves, so its time is free for it. Otherwise the session
// stays where it is.
func ownSession(booked bool, others int) bool { return booked && others == 0 }

// move takes a booking to another time or topic, or into a planned session:
// with its session when that was made for it and nobody else is in it.
func (s *Service) move(ctx context.Context, q *supportdb.Queries, h heldBooking, t supportdb.GetSupportTeacherRow, topic supportdb.GetTopicRow,
	start, end time.Time, students []int32, join string) (supportdb.GetSessionRow, error) {
	var none supportdb.GetSessionRow
	was := h.session
	leftIn, err := q.BookedLeft(ctx, supportdb.BookedLeftParams{BookingID: h.b.ID, SessionID: was.ID})
	if err != nil {
		return none, err
	}
	alone := !h.gone && ownSession(was.Booked, int(leftIn.Everybody-leftIn.Mine))
	if join != "" {
		h.b.OnlyMine = false
	}
	var but leaving
	if !h.gone {
		but.students = was.ID
	}
	if alone {
		but.support = was.ID
	}
	if !alone && !h.gone && join == "" && t.TeacherID == was.TeacherID && start.Equal(was.StartsAt.Time) {
		return none, &InputError{"other students are in this lesson too: for another topic, choose another time"}
	}
	p := placing{t: t, students: students, join: join, topic: topic, start: start, end: end, onlyMine: h.b.OnlyMine}
	if alone && join == "" && t.TeacherID == was.TeacherID {
		names, err := studentNames(ctx, q, students)
		if err != nil {
			return none, err
		}
		c, err := s.bookCalendar(ctx, q, t.TeacherID, students, end)
		if err != nil {
			return none, err
		}
		if err := c.check(t.TeacherID, start, end, s.now().Add(notice(t.NoticeHours)), students, names, but); err != nil {
			return none, err
		}
		if err := q.MoveSession(ctx, supportdb.MoveSessionParams{ID: was.ID, TopicID: topic.ID, StartsAt: ts(start), EndsAt: ts(end),
			Capacity: seats(was.Capacity, len(students)), Open: was.Open}); err != nil {
			return none, err
		}
		if err := q.SetMaybeKnown(ctx, supportdb.SetMaybeKnownParams{ID: h.b.ID, Known: lessonKeys(c.perhaps(students, start, end, names, but.students))}); err != nil {
			return none, err
		}
		if err := q.ForgetReminders(ctx, uuidString(was.ID)); err != nil {
			return none, err
		}
		now, err := q.GetSession(ctx, was.ID)
		if err != nil {
			return none, err
		}
		for _, id := range students {
			if err := s.seat(ctx, q, id, h.rows[id], h.b.ID, now); err != nil {
				return none, err
			}
		}
		return now, nil
	}
	now, err := s.place(ctx, q, &p, but)
	if err != nil {
		return none, err
	}
	if err := q.MoveBooking(ctx, supportdb.MoveBookingParams{ID: h.b.ID, SessionID: now.ID}); err != nil {
		return none, err
	}
	if err := q.SetOnlyMine(ctx, supportdb.SetOnlyMineParams{ID: h.b.ID, OnlyMine: h.b.OnlyMine}); err != nil {
		return none, err
	}
	if err := q.SetMaybeKnown(ctx, supportdb.SetMaybeKnownParams{ID: h.b.ID, Known: p.maybe}); err != nil {
		return none, err
	}
	for _, id := range students {
		if err := s.seat(ctx, q, id, h.rows[id], h.b.ID, now); err != nil {
			return none, err
		}
	}
	if !h.gone {
		if _, err := s.afterLeaving(ctx, q, was, h.b.ID, byBooker, "Moved to another time"); err != nil {
			return none, err
		}
	}
	return now, s.fill(ctx, q, now, t, join == "" && !h.b.OnlyMine)
}

// tellChanged tells whom a change of a booking concerns (those left out know
// already).
func (s *Service) tellChanged(ctx context.Context, q *supportdb.Queries, h heldBooking, t supportdb.GetSupportTeacherRow, now supportdb.GetSessionRow,
	stay, added, left []int32, noted bool) error {
	was := h.session
	timed := h.gone || !now.StartsAt.Time.Equal(was.StartsAt.Time) || now.TeacherID != was.TeacherID
	retopic := now.TopicID != was.TopicID
	names, err := studentNames(ctx, q, slices.Concat(stay, added, left))
	if err != nil {
		return err
	}
	for _, id := range added {
		if err := s.tellBooked(ctx, q, id, h.booker, now, t); err != nil {
			return err
		}
	}
	for _, id := range stay {
		switch {
		case h.gone:
			err = s.tellBooked(ctx, q, id, h.booker, now, t)
		case timed:
			err = s.notify(ctx, q, "student", id, "Support lesson moved: "+now.TopicName, s.when(now.StartsAt.Time)+" with "+
				name(t.FirstName, t.LastName)+where(now.Room, now.MeetingLink)+", not "+s.when(was.StartsAt.Time)+". Moved by "+h.booker+
				". "+s.cantCome(now.StartsAt.Time, t.NoticeHours))
		case retopic:
			err = s.notify(ctx, q, "student", id, "Support lesson changed: "+now.TopicName,
				s.when(now.StartsAt.Time)+". The topic is now "+now.TopicName+", not "+was.TopicName+".")
		}
		if err != nil {
			return err
		}
	}
	all := s.when(now.StartsAt.Time) + ", " + listNames(names, slices.Concat(stay, added))
	switch {
	case h.gone:
		return s.notify(ctx, q, "teacher", now.TeacherID, "Booked by "+h.booker+": "+now.TopicName, all+noteText(h.b.Note))
	case timed && now.TeacherID != was.TeacherID:
		if err := s.notify(ctx, q, "teacher", was.TeacherID, "Booking cancelled: "+was.TopicName, s.when(was.StartsAt.Time)+", "+
			listNames(names, h.here)+": "+h.booker+" moved it to "+name(t.FirstName, t.LastName)+"."); err != nil {
			return err
		}
		return s.notify(ctx, q, "teacher", now.TeacherID, "Booked by "+h.booker+": "+now.TopicName, all+noteText(h.b.Note))
	case timed:
		return s.notify(ctx, q, "teacher", now.TeacherID, "Booking moved: "+now.TopicName, all+", not "+s.when(was.StartsAt.Time)+". By "+h.booker+".")
	case retopic, noted, len(added) > 0, len(left) > 0:
		return s.notify(ctx, q, "teacher", now.TeacherID, "Booking changed: "+now.TopicName, all+". By "+h.booker+".")
	}
	return nil
}

// afterLeaving looks at a session some have left: one made for a booking ends
// with its last student, and a booking with none left is over. ended: the
// session did.
func (s *Service) afterLeaving(ctx context.Context, q *supportdb.Queries, session supportdb.GetSessionRow, booking pgtype.UUID, by, reason string) (ended bool, err error) {
	left, err := q.BookedLeft(ctx, supportdb.BookedLeftParams{BookingID: booking, SessionID: session.ID})
	if err != nil {
		return false, err
	}
	if booking.Valid && left.Mine == 0 {
		b, err := q.LockBooking(ctx, booking)
		if err != nil {
			return false, err
		}
		if b.SessionID == session.ID {
			if err := q.CancelBooking(ctx, supportdb.CancelBookingParams{ID: booking, CancelledBy: optText(by), CancelReason: reason}); err != nil {
				return false, err
			}
		}
	}
	if !session.Booked || left.Everybody > 0 || session.Status != SessionScheduled {
		return false, nil
	}
	return true, q.SetSessionStatus(ctx, supportdb.SetSessionStatusParams{ID: session.ID, Status: SessionCancelled, CancelReason: reason})
}

// CancelBooking is the teacher who booked cancelling: their students are
// taken off, and the session ends if nobody else is in it.
func (s *Service) CancelBooking(ctx context.Context, teacher int32, id, reason string) (Booking, error) {
	bid, ok := parseUUID(id)
	if !ok {
		return Booking{}, ErrNotFound
	}
	reason, err := trimmed(reason, reasonMax, "the reason")
	if err != nil {
		return Booking{}, err
	}
	if reason == "" {
		return Booking{}, &InputError{"say in a few words why: the students and the support teacher read it"}
	}
	err = postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		h, err := s.lockBooking(ctx, tx, q, teacher, bid, 0)
		if err != nil {
			return err
		}
		if h.gone || h.session.Status != SessionScheduled || !s.now().Before(h.session.StartsAt.Time) {
			return &StateError{CodeClosed, "The lesson has begun, is over or is cancelled already."}
		}
		names, err := studentNames(ctx, q, h.here)
		if err != nil {
			return err
		}
		for _, student := range h.here {
			r := h.rows[student]
			waits, err := s.release(ctx, q, r.ID, supportdb.CancelRequestParams{CancelledBy: optText("teacher"),
				CancelReason: reason, CancelDetail: optText(detailBooker)}, false)
			if err != nil {
				return err
			}
			body := s.when(h.session.StartsAt.Time) + " is cancelled by " + h.booker + ". You don't need to come." + reasonText(reason)
			if waits {
				body += " Your own request waits for a new time."
			}
			if err := s.notify(ctx, q, "student", student, "Support lesson cancelled: "+h.session.TopicName, body); err != nil {
				return err
			}
		}
		if _, err := s.afterLeaving(ctx, q, h.session, bid, byBooker, reason); err != nil {
			return err
		}
		return s.notify(ctx, q, "teacher", h.session.TeacherID, "Booking cancelled: "+h.session.TopicName,
			s.when(h.session.StartsAt.Time)+", "+listNames(names, h.here)+". By "+h.booker+"."+reasonText(reason))
	})
	if err != nil {
		return Booking{}, err
	}
	return s.booking(ctx, bid)
}

// endBookings closes the bookings of a session the support teacher or the
// office cancelled, and tells the teachers who made them what they can do.
func (s *Service) endBookings(ctx context.Context, q *supportdb.Queries, session supportdb.GetSessionRow, by, who, reason, next string) error {
	bookings, err := q.BookingsIn(ctx, []pgtype.UUID{session.ID})
	if err != nil {
		return err
	}
	for _, b := range bookings {
		if b.CancelledAt.Valid {
			continue
		}
		if err := q.CancelBooking(ctx, supportdb.CancelBookingParams{ID: b.ID, CancelledBy: optText(by), CancelReason: reason}); err != nil {
			return err
		}
		if err := s.tellBooker(ctx, q, b.TeacherID, b.ID, "Support lesson cancelled: "+session.TopicName,
			s.when(session.StartsAt.Time)+" is cancelled by "+who+"."+reasonText(reason)+" "+next); err != nil {
			return err
		}
	}
	return nil
}

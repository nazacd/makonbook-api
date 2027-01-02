package support

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/satresults"
	"github.com/nazacd/makonbook-api/internal/support/supportdb"
)

// What a teacher sees of their bookings (spec 36.7): the sheet to book with,
// in one call, and the bookings with who came.

func groupSubject(group string) string {
	switch subject, _ := satresults.GroupSubject(group); subject {
	case satresults.Math:
		return "math"
	case satresults.English:
		return "english"
	}
	return ""
}

// BookWith is the support teacher a teacher books with.
type BookWith struct {
	ID          int32    `json:"id"`
	Name        string   `json:"name"`
	PhotoURL    *string  `json:"photo_url"`
	Headline    string   `json:"headline"`
	Subjects    []string `json:"subjects"` // none: both
	Languages   string   `json:"languages"`
	Room        string   `json:"room"`
	Online      bool     `json:"online"` // no room, a meeting link
	NoticeHours int      `json:"notice_hours"`
}

// With is the attached support teacher, or why there is no booking now.
type With struct {
	SupportTeacher *BookWith `json:"support_teacher"`
	WhyNot         *string   `json:"why_not"`
	Message        *string   `json:"message"`
}

func (w *With) no(why, message string) { w.WhyNot, w.Message = &why, &message }

// with reads the support teacher a teacher books with (nil row: none).
func (s *Service) with(ctx context.Context, q *supportdb.Queries, teacher int32) (With, *supportdb.GetSupportTeacherRow, error) {
	var out With
	id, err := q.AttachedTo(ctx, teacher)
	if errors.Is(err, pgx.ErrNoRows) {
		out.no(CodeNoSupport, noSupportText)
		return out, nil, nil
	}
	if err != nil {
		return out, nil, err
	}
	t, err := q.GetSupportTeacher(ctx, id)
	if err != nil {
		return out, nil, err
	}
	out.SupportTeacher = &BookWith{ID: id, Name: name(t.FirstName, t.LastName), PhotoURL: teacherPhoto(t.PhotoID), Headline: t.Headline,
		Subjects: t.Subjects, Languages: t.Languages, Room: t.Room, Online: t.Room == "" && t.MeetingLink != "", NoticeHours: int(t.NoticeHours)}
	if out.SupportTeacher.Subjects == nil {
		out.SupportTeacher.Subjects = []string{}
	}
	if !givesNow(t) {
		out.no(whyOff, offText(t))
	}
	return out, &t, nil
}

// OptionStudent is a student a teacher may book for, with what they have in
// the days to choose from.
type OptionStudent struct {
	ID       int32   `json:"id"`
	Name     string  `json:"name"`
	PhotoURL *string `json:"photo_url"`
	Chosen   bool    `json:"chosen"`
	Busy     []Busy  `json:"busy"`
}

// JoinOption is a planned session with places left.
type JoinOption struct {
	SessionID string    `json:"session_id"`
	Topic     TopicRef  `json:"topic"`
	StartsAt  time.Time `json:"starts_at"`
	EndsAt    time.Time `json:"ends_at"`
	Room      string    `json:"room"`
	Places    int       `json:"places"` // left
	Taken     int       `json:"taken"`
	SameTopic bool      `json:"same_topic"`
	Suits     bool      `json:"suits"`
	Busy      []int32   `json:"busy"`
	Maybe     []int32   `json:"maybe"`
}

// BookOptions is everything the booking sheet shows.
type BookOptions struct {
	With
	Subject *string `json:"subject"` // the group's, null: not known
	Topics  []Topic `json:"topics"`  // the group's subject first
	Recent  []Topic `json:"recent"`
	Topic   *int64  `json:"topic"`
	Minutes int     `json:"minutes"`
	// OwnWordsMinutes is the length for a topic in the teacher's own words.
	OwnWordsMinutes int             `json:"own_words_minutes"`
	Until           string          `json:"until"` // the last day to choose
	Students        []OptionStudent `json:"students"`
	Slots           []Slot          `json:"slots"`
	Join            []JoinOption    `json:"join"`
}

// OptionsInput is what the sheet was opened for.
type OptionsInput struct {
	GroupID   int32
	Students  []int32
	TopicID   int64
	OwnWords  bool // the topic will be in the teacher's own words
	BookingID string
}

func topicRow(r supportdb.GetTopicRow) Topic {
	return Topic{ID: r.ID, Subject: r.Subject, Name: r.Name, Description: r.Description, Minutes: int(r.Minutes), Capacity: int(r.Capacity)}
}

// BookOptions reads everything a teacher needs to book, or to move a booking.
func (s *Service) BookOptions(ctx context.Context, teacher int32, in OptionsInput) (BookOptions, error) {
	q := supportdb.New(s.pool)
	out := BookOptions{Topics: []Topic{}, Recent: []Topic{}, Minutes: writtenMins, OwnWordsMinutes: writtenMins, Students: []OptionStudent{}, Slots: []Slot{}, Join: []JoinOption{},
		Until: s.today().Time.AddDate(0, 0, bookDays-1).Format(time.DateOnly)}
	with, t, err := s.with(ctx, q, teacher)
	if err != nil {
		return out, err
	}
	out.With = with

	// Moving a booking: its students and topic; its own place counts as free.
	var but leaving
	var moving *Booking
	if in.BookingID != "" {
		bid, ok := parseUUID(in.BookingID)
		if !ok {
			return out, ErrNotFound
		}
		b, err := s.bookingOf(ctx, bid, teacher)
		if err != nil {
			return out, err
		}
		moving = &b
		if b.Status == BookingBooked {
			sid, _ := parseUUID(b.SessionID)
			but.students = sid
			if b.own {
				but.support = sid
			}
		}
		if len(in.Students) == 0 {
			in.Students = b.again
		}
		if in.TopicID == 0 && !in.OwnWords {
			in.TopicID = b.Topic.ID
		}
	}

	own, err := s.ownStudents(ctx, q, teacher)
	if err != nil {
		return out, err
	}
	if len(in.Students) > maxBooked {
		return out, &InputError{"too many students"}
	}
	ids := []int32{}
	for _, r := range own {
		if ticked := slices.Contains(in.Students, r.StudentClientID); (ticked || (in.GroupID != 0 && r.GroupID == in.GroupID)) && !slices.Contains(ids, r.StudentClientID) {
			ids = append(ids, r.StudentClientID)
			out.Students = append(out.Students, OptionStudent{ID: r.StudentClientID, Name: name(r.FirstName, r.LastName), PhotoURL: photoURL(r.PhotoID),
				Chosen: ticked, Busy: []Busy{}})
		}
	}
	if moving != nil { // someone who left the group since stays in the booking
		for _, b := range moving.Students {
			if slices.Contains(in.Students, b.ID) && !slices.Contains(ids, b.ID) {
				ids = append(ids, b.ID)
				out.Students = append(out.Students, OptionStudent{ID: b.ID, Name: b.Name, Chosen: true, Busy: []Busy{}})
			}
		}
	}
	for _, id := range in.Students {
		if !slices.Contains(ids, id) {
			return out, &InputError{"you can book for the students of your own groups"}
		}
	}
	chosen := in.Students
	if len(chosen) == 0 {
		chosen = ids
	}

	// The subject: the group's name says it, or the support teacher's only one.
	subject := ""
	for _, r := range own {
		if in.GroupID != 0 && r.GroupID == in.GroupID {
			subject = groupSubject(r.GroupName)
			break
		}
	}
	if in.GroupID == 0 {
		subject = subjectOf(own, chosen)
	}
	if t != nil && len(t.Subjects) == 1 {
		subject = t.Subjects[0]
	}
	if err := s.optionTopics(ctx, q, teacher, t, subject, in.TopicID, &out); err != nil {
		return out, err
	}
	if in.OwnWords {
		out.Topic, out.Minutes = nil, writtenMins
	}
	if t == nil {
		return out, nil
	}
	if moving != nil && in.TopicID == moving.Topic.ID { // it keeps its length
		out.Minutes = int(moving.EndsAt.Sub(moving.StartsAt) / time.Minute)
	}
	c, err := s.bookCalendar(ctx, q, t.TeacherID, ids, time.Time{})
	if err != nil {
		return out, err
	}
	if out.WhyNot != nil {
		return out, nil
	}
	after := s.now().Add(notice(t.NoticeHours))
	out.Slots = bestFirst(c.slots(t.TeacherID, out.Minutes, after, ids, chosen, but), chosen)
	if out.Join, err = s.toJoin(ctx, q, c, *t, after, ids, chosen, out.Topic, but); err != nil {
		return out, err
	}
	c.explain(out.Students, out.Slots, out.Join, but.students)
	switch who := name(t.FirstName, t.LastName); {
	case len(out.Join) > 0:
	case len(c.hours[t.TeacherID]) == 0:
		out.no(whyNoHours, who+" has no weekly hours yet. Please ask them, or the office, to add some.")
	case len(out.Slots) == 0:
		out.no(whyNoTime, who+" has no free time in the next 14 days.")
	}
	return out, nil
}

// explain gives each student what they have at the times offered, and their
// support sessions; the lessons that are in nobody's way are left out, so a
// phone gets little.
func (c *calendar) explain(students []OptionStudent, slots []Slot, join []JoinOption, but pgtype.UUID) {
	for i, st := range students {
		for _, b := range c.students[st.ID] {
			if (but.Valid && b.session == but) || (b.Kind == busyLesson &&
				!slices.ContainsFunc(slots, func(s Slot) bool { return b.meets(s.StartsAt, s.EndsAt) }) &&
				!slices.ContainsFunc(join, func(j JoinOption) bool { return b.meets(j.StartsAt, j.EndsAt) })) {
				continue
			}
			students[i].Busy = append(students[i].Busy, b)
		}
	}
}

// optionTopics fills in the topics, the last ones booked, and the proposed
// one with its length.
func (s *Service) optionTopics(ctx context.Context, q *supportdb.Queries, teacher int32, t *supportdb.GetSupportTeacherRow, subject string, asked int64, out *BookOptions) error {
	if subject != "" {
		out.Subject = &subject
	}
	given := func(v string) bool { return t == nil || teaches(t.Subjects, v) }
	topics, err := s.topics(ctx, q)
	if err != nil {
		return err
	}
	for _, tp := range topics {
		if given(tp.Subject) {
			out.Topics = append(out.Topics, tp)
		}
	}
	sort.SliceStable(out.Topics, func(i, j int) bool { return out.Topics[i].Subject == subject && out.Topics[j].Subject != subject })
	recent, err := q.RecentTopics(ctx, teacher)
	if err != nil {
		return err
	}
	for _, r := range recent {
		if given(r.Subject) && (subject == "" || r.Subject == subject) && len(out.Recent) < recentTopics {
			out.Recent = append(out.Recent, topicRow(supportdb.GetTopicRow{ID: r.ID, Subject: r.Subject, Name: r.Name, Description: r.Description,
				Minutes: r.Minutes, Capacity: r.Capacity}))
		}
	}
	if asked != 0 {
		tp, err := q.GetTopic(ctx, asked)
		if errors.Is(err, pgx.ErrNoRows) {
			return &InputError{"choose one of the topics"}
		}
		if err != nil {
			return err
		}
		if out.Minutes = int(tp.Minutes); given(tp.Subject) { // else: another must be chosen
			out.Topic = &tp.ID
		}
		return nil
	}
	if len(out.Recent) > 0 {
		out.Topic, out.Minutes = &out.Recent[0].ID, out.Recent[0].Minutes
	}
	return nil
}

// toJoin lists the planned sessions a teacher may join, those of the topic
// first.
func (s *Service) toJoin(ctx context.Context, q *supportdb.Queries, c *calendar, t supportdb.GetSupportTeacherRow, after time.Time,
	ids, chosen []int32, topic *int64, but leaving) ([]JoinOption, error) {
	rows, err := q.SessionsToJoin(ctx, supportdb.SessionsToJoinParams{TeacherID: t.TeacherID, After: ts(after), Until: ts(s.bookUntil())})
	if err != nil {
		return nil, err
	}
	out := []JoinOption{}
	for _, r := range rows {
		if r.Taken >= int32(r.Capacity) || r.ID == but.students {
			continue
		}
		j := JoinOption{SessionID: uuidString(r.ID), Topic: TopicRef{r.TopicID, r.Subject, r.TopicName}, StartsAt: r.StartsAt.Time.UTC(), EndsAt: r.EndsAt.Time.UTC(),
			Room: r.Room, Places: int(r.Capacity) - int(r.Taken), Taken: int(r.Taken), SameTopic: topic != nil && *topic == r.TopicID}
		j.Busy, j.Maybe = c.busyOf(ids, r.StartsAt.Time, r.EndsAt.Time, but.students)
		j.Suits = suits(chosen, j.Busy, j.Maybe)
		out = append(out, j)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].SameTopic && !out[j].SameTopic })
	return out, nil
}

// BookedStudent is a student of a booking.
type BookedStudent struct {
	ID           int32   `json:"id"`
	Name         string  `json:"name"`
	Status       string  `json:"status"`       // booked | done (came) | missed | cancelled
	CancelledBy  *string `json:"cancelled_by"` // student | support_teacher | teacher | office
	CancelReason string  `json:"cancel_reason"`
}

// Booking is a teacher's students in a support session.
type Booking struct {
	ID             string          `json:"id"`
	Status         string          `json:"status"` // booked | held | cancelled
	SessionID      string          `json:"session_id"`
	StartsAt       time.Time       `json:"starts_at"`
	EndsAt         time.Time       `json:"ends_at"`
	Topic          TopicRef        `json:"topic"`
	SupportTeacher Person          `json:"support_teacher"`
	Room           string          `json:"room"`
	MeetingLink    string          `json:"meeting_link"`
	Note           string          `json:"note"`         // for the support teacher
	SessionNote    string          `json:"session_note"` // the support teacher's, for the students
	OnlyMine       bool            `json:"only_mine"`
	Students       []BookedStudent `json:"students"`
	Others         int             `json:"others"` // other people's students in the session
	CanChange      bool            `json:"can_change"`
	CanCancel      bool            `json:"can_cancel"`
	Problem        *Problem        `json:"problem"`
	CancelledBy    *string         `json:"cancelled_by"`
	CancelReason   string          `json:"cancel_reason"`
	CreatedAt      time.Time       `json:"created_at"`

	again []int32 // who comes along when it moves
	own   bool    // …and so does the session (ownSession)
}

// whoCancelled says which person cancelled a request, null while it stands.
func whoCancelled(by, detail pgtype.Text) *string {
	if !by.Valid {
		return nil
	}
	who := byOffice
	switch {
	case by.String == "student":
		who = byStudent
	case by.String == "teacher" && detail.String == detailBooker:
		who = byBooker
	case by.String == "teacher":
		who = bySupport
	}
	return &who
}

func (s *Service) bookingsOf(ctx context.Context, q *supportdb.Queries, p supportdb.BookingsOfParams) (out []Booking, total int, err error) {
	rows, err := q.BookingsOf(ctx, p)
	if err != nil {
		return nil, 0, err
	}
	if len(rows) > 0 {
		total = int(rows[0].Total)
	}
	ids := make([]pgtype.UUID, len(rows))
	coming := []planned{}
	for i, r := range rows {
		ids[i] = r.ID
		if r.SessionStatus == SessionScheduled && !r.CancelledAt.Valid {
			coming = append(coming, plannedOf(r.SessionID, r.SupportTeacherID, r.StartsAt, r.EndsAt))
		}
	}
	students, err := q.BookingStudents(ctx, ids)
	if err != nil {
		return nil, 0, err
	}
	by := map[pgtype.UUID][]supportdb.BookingStudentsRow{}
	for _, r := range students {
		by[r.BookingID] = append(by[r.BookingID], r)
	}
	problems, err := s.problems(ctx, q, coming)
	if err != nil {
		return nil, 0, err
	}
	now := s.now()
	out = make([]Booking, 0, len(rows))
	for _, r := range rows {
		b := Booking{ID: uuidString(r.ID), Status: BookingBooked, SessionID: uuidString(r.SessionID), StartsAt: r.StartsAt.Time.UTC(), EndsAt: r.EndsAt.Time.UTC(),
			Topic: TopicRef{r.TopicID, r.Subject, r.TopicName}, SupportTeacher: Person{r.SupportTeacherID, name(r.SupportFirst, r.SupportLast)}, Room: r.Room,
			MeetingLink: r.MeetingLink, Note: r.Note, SessionNote: r.SessionNote, OnlyMine: r.OnlyMine, Students: []BookedStudent{}, Others: int(r.Others),
			Problem: problems[r.ID], CancelledBy: textPtr(r.CancelledBy), CancelReason: r.CancelReason, CreatedAt: r.CreatedAt.Time.UTC(),
			own: ownSession(r.Booked, int(r.Others))}
		switch {
		case r.CancelledAt.Valid:
			b.Status = BookingCancelled
		case r.SessionStatus == SessionCancelled: // by an image from before bookings
			by := bySupport
			b.Status, b.CancelledBy, b.CancelReason = BookingCancelled, &by, r.SessionReason
		case r.SessionStatus == SessionDone || !now.Before(b.EndsAt):
			b.Status = BookingHeld
		}
		gone := b.Status == BookingCancelled
		for _, p := range placesOf(by[r.ID]) {
			st := BookedStudent{ID: p.StudentClientID, Name: name(p.FirstName, p.LastName), Status: p.Status, CancelledBy: whoCancelled(p.CancelledBy, p.CancelDetail),
				CancelReason: p.CancelReason}
			if p.Status == StatusBooked || (gone && (p.Status == StatusWaiting || p.CancelDetail.String == detailSession)) {
				b.again = append(b.again, p.StudentClientID)
			}
			if p.Status == StatusWaiting { // of a cancelled one: the student's own request waits on
				st.Status, st.CancelledBy, st.CancelReason = StatusCancelled, b.CancelledBy, b.CancelReason
			}
			b.Students = append(b.Students, st)
		}
		b.CanCancel = b.Status == BookingBooked && now.Before(b.StartsAt)
		b.CanChange = b.CanCancel || (gone && len(b.again) > 0 && *b.CancelledBy != byStudent && *b.CancelledBy != byBooker)
		out = append(out, b)
	}
	return out, total, nil
}

// booking reads one booking.
func (s *Service) booking(ctx context.Context, id pgtype.UUID) (Booking, error) {
	return s.bookingOf(ctx, id, 0)
}

// bookingOf reads one booking of a teacher (0: anybody's).
func (s *Service) bookingOf(ctx context.Context, id pgtype.UUID, teacher int32) (Booking, error) {
	q := supportdb.New(s.pool)
	if teacher != 0 {
		if p, err := q.BookingPlace(ctx, id); errors.Is(err, pgx.ErrNoRows) || (err == nil && p.TeacherID != teacher) {
			return Booking{}, ErrNotFound
		} else if err != nil {
			return Booking{}, err
		}
	}
	list, _, err := s.bookingsOf(ctx, q, supportdb.BookingsOfParams{ID: id, Now: ts(s.now()), Page: 1})
	if err != nil {
		return Booking{}, err
	}
	if len(list) == 0 {
		return Booking{}, ErrNotFound
	}
	return list[0], nil
}

// Booking reads one of a teacher's bookings.
func (s *Service) Booking(ctx context.Context, teacher int32, id string) (Booking, error) {
	bid, ok := parseUUID(id)
	if !ok {
		return Booking{}, ErrNotFound
	}
	if err := s.closeOldNow(ctx); err != nil {
		return Booking{}, err
	}
	return s.bookingOf(ctx, bid, teacher)
}

// Bookings is a teacher's list.
type Bookings struct {
	With
	Coming    []Booking `json:"coming"` // booked, by time, and those to book again: all of them
	Past      []Booking `json:"past"`   // the others, latest first, a page
	PastTotal int       `json:"past_total"`
}

const (
	comingMax = 1000 // never reached: 14 days of bookings
	pastPage  = 20   // unless the app asks for another number
	pastMax   = 100
)

// Bookings lists a teacher's bookings: every one to come, and a page of the
// past ones (limit 0: pastPage).
func (s *Service) Bookings(ctx context.Context, teacher int32, offset, limit int) (Bookings, error) {
	q := supportdb.New(s.pool)
	var out Bookings
	if limit == 0 {
		limit = pastPage
	}
	if offset < 0 || offset > 1_000_000 || limit < 1 || limit > pastMax {
		return out, &InputError{fmt.Sprintf("limit is 1 to %d, and offset not below 0", pastMax)}
	}
	if err := s.closeOldNow(ctx); err != nil {
		return out, err
	}
	teacher, err := people.CurrentTeacher(ctx, s.pool, teacher)
	if errors.Is(err, people.ErrNotFound) {
		return out, ErrForbidden
	}
	if err != nil {
		return out, err
	}
	if out.With, _, err = s.with(ctx, q, teacher); err != nil {
		return out, err
	}
	p := supportdb.BookingsOfParams{TeacherID: teacher, Now: ts(s.now()), Coming: true, Page: comingMax}
	if out.Coming, _, err = s.bookingsOf(ctx, q, p); err != nil {
		return out, err
	}
	p.Coming, p.Page, p.Skip = false, int32(limit), int32(offset)                                               //nolint:gosec // checked
	if out.Past, out.PastTotal, err = s.bookingsOf(ctx, q, p); err == nil && len(out.Past) == 0 && offset > 0 { // past the end
		p.Page, p.Skip = 1, 0
		_, out.PastTotal, err = s.bookingsOf(ctx, q, p)
	}
	return out, err
}

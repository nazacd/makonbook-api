package support

import (
	"context"
	"errors"
	"math"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/postgres"
	"github.com/nazacd/makonbook-api/internal/support/supportdb"
)

// The support teachers' side (spec 36.4): the requests waiting by topic,
// planning a session inside their hours, their sessions and students, their
// hours and profile, and their ratings without names.

// Profile is a support teacher's own record.
type Profile struct {
	ID          int32    `json:"id"`
	Name        string   `json:"name"`
	PhotoURL    *string  `json:"photo_url"`
	Office      Office   `json:"office"`
	Headline    string   `json:"headline"`
	Bio         string   `json:"bio"`
	Subjects    []string `json:"subjects"`
	Languages   string   `json:"languages"`
	Room        string   `json:"room"`
	MeetingLink string   `json:"meeting_link"`
	NoticeHours int      `json:"notice_hours"`
	Active      bool     `json:"active"` // students find them; the office turns it off
}

func profileOf(r supportdb.GetSupportTeacherRow) Profile {
	p := Profile{ID: r.TeacherID, Name: name(r.FirstName, r.LastName), PhotoURL: photoURL(r.PhotoID), Office: Office{r.OfficeID, r.OfficeName},
		Headline: r.Headline, Bio: r.Bio, Subjects: r.Subjects, Languages: r.Languages, Room: r.Room, MeetingLink: r.MeetingLink,
		NoticeHours: int(r.NoticeHours), Active: r.Active}
	if p.Subjects == nil {
		p.Subjects = []string{}
	}
	return p
}

// Waiting is a request waiting for a time.
type Waiting struct {
	ID        string    `json:"id"`
	Student   Person    `json:"student"`
	Note      string    `json:"note"`
	CreatedAt time.Time `json:"created_at"`
}

// WaitingTopic is the requests waiting for one topic.
type WaitingTopic struct {
	Topic    Topic     `json:"topic"`
	Requests []Waiting `json:"requests"`
}

// SessionStudent is a student's place in a session.
type SessionStudent struct {
	RequestID   string  `json:"request_id"`
	Student     Person  `json:"student"`
	Status      string  `json:"status"` // booked | done | missed | cancelled
	Note        string  `json:"note"`
	CancelledBy *string `json:"cancelled_by"`
}

// Session is a planned support lesson.
type Session struct {
	ID           string           `json:"id"`
	Topic        Topic            `json:"topic"`
	StartsAt     time.Time        `json:"starts_at"`
	EndsAt       time.Time        `json:"ends_at"`
	Capacity     int              `json:"capacity"`
	Taken        int              `json:"taken"` // seats taken: booked, done or missed
	Room         string           `json:"room"`
	MeetingLink  string           `json:"meeting_link"`
	Note         string           `json:"note"`
	Open         bool             `json:"open"` // new requests for the topic join it
	Status       string           `json:"status"`
	CancelReason string           `json:"cancel_reason"`
	Students     []SessionStudent `json:"students"`
}

// Review is a student's rating, without their name.
type Review struct {
	Rating   int       `json:"rating"`
	Feedback string    `json:"feedback"`
	Topic    string    `json:"topic"`
	At       time.Time `json:"at"`
}

// Reviews is a teacher's ratings.
type Reviews struct {
	Average float64  `json:"average"` // 0 with none
	Count   int      `json:"count"`
	Recent  []Review `json:"recent"`
}

// Planner is a support teacher's page.
type Planner struct {
	Profile  Profile        `json:"profile"`
	Hours    []Window       `json:"hours"`
	Topics   []Topic        `json:"topics"` // the ones they give
	Waiting  []WaitingTopic `json:"waiting"`
	Sessions []Session      `json:"sessions"` // planned, the ones not closed yet first
	History  []Session      `json:"history"`  // done or cancelled, latest first
	Reviews  Reviews        `json:"reviews"`
}

// allTopics reads every topic by id, retired ones too (old sessions keep theirs).
func allTopics(ctx context.Context, q *supportdb.Queries) (map[int64]Topic, error) {
	rows, err := q.AllTopics(ctx)
	if err != nil {
		return nil, err
	}
	out := map[int64]Topic{}
	for _, r := range rows {
		out[r.ID] = Topic{ID: r.ID, Subject: r.Subject, Name: r.Name, Description: r.Description, Minutes: int(r.Minutes), Capacity: int(r.Capacity)}
	}
	return out, nil
}

// sessionsOf reads a teacher's sessions with their students.
func (s *Service) sessionsOf(ctx context.Context, q *supportdb.Queries, teacher int32, topics map[int64]Topic) (planned, history []Session, err error) {
	rows, err := q.SessionsOf(ctx, supportdb.SessionsOfParams{TeacherID: teacher, Since: ts(s.now().Add(-historySince))})
	if err != nil {
		return nil, nil, err
	}
	ids := make([]pgtype.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	people, err := q.SessionPeople(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	by := map[pgtype.UUID][]SessionStudent{}
	taken := map[pgtype.UUID]int{}
	for _, p := range people {
		by[p.SessionID] = append(by[p.SessionID], SessionStudent{RequestID: uuidString(p.ID), Student: Person{p.StudentClientID, name(p.FirstName, p.LastName)},
			Status: p.Status, Note: p.Note, CancelledBy: textPtr(p.CancelledBy)})
		if p.Status != StatusCancelled {
			taken[p.SessionID]++
		}
	}
	planned, history = []Session{}, []Session{}
	for _, r := range rows {
		ss := Session{ID: uuidString(r.ID), Topic: topics[r.TopicID], StartsAt: r.StartsAt.Time.UTC(), EndsAt: r.EndsAt.Time.UTC(),
			Capacity: int(r.Capacity), Taken: taken[r.ID], Room: r.Room, MeetingLink: r.MeetingLink, Note: r.Note, Open: r.Open,
			Status: r.Status, CancelReason: r.CancelReason, Students: by[r.ID]}
		if ss.Students == nil {
			ss.Students = []SessionStudent{}
		}
		if r.Status == SessionScheduled {
			planned = append(planned, ss)
		} else {
			history = append(history, ss)
		}
	}
	sort.SliceStable(history, func(i, j int) bool { return history[i].StartsAt.After(history[j].StartsAt) })
	return planned, history, nil
}

func reviewsOf(rows []supportdb.ReviewsOfRow) Reviews {
	out := Reviews{Recent: []Review{}}
	sum := 0
	for _, r := range rows {
		sum += int(r.Rating)
	}
	if out.Count = len(rows); out.Count > 0 {
		out.Average = math.Round(float64(sum)/float64(out.Count)*10) / 10
	}
	return out
}

// Planner is a support teacher's page.
func (s *Service) Planner(ctx context.Context, teacher int32) (Planner, error) {
	q := supportdb.New(s.pool)
	if err := s.closeOldNow(ctx); err != nil {
		return Planner{}, err
	}
	teacher, err := people.CurrentTeacher(ctx, s.pool, teacher) // the card's, if joined to it since
	if errors.Is(err, people.ErrNotFound) {
		return Planner{}, ErrForbidden
	}
	if err != nil {
		return Planner{}, err
	}
	t, err := givesSupport(ctx, q, teacher)
	if err != nil {
		return Planner{}, err
	}
	return s.planner(ctx, q, t)
}

// planner reads a support teacher's page from their record.
func (s *Service) planner(ctx context.Context, q *supportdb.Queries, t supportdb.GetSupportTeacherRow) (Planner, error) {
	teacher := t.TeacherID
	out := Planner{Profile: profileOf(t), Topics: []Topic{}, Waiting: []WaitingTopic{}}
	hours, err := s.hours(ctx, q, []int32{teacher})
	if err != nil {
		return Planner{}, err
	}
	if out.Hours = hours[teacher]; out.Hours == nil {
		out.Hours = []Window{}
	}
	active, err := s.topics(ctx, q)
	if err != nil {
		return Planner{}, err
	}
	for _, tp := range active {
		if teaches(t.Subjects, tp.Subject) {
			out.Topics = append(out.Topics, tp)
		}
	}
	every, err := allTopics(ctx, q)
	if err != nil {
		return Planner{}, err
	}
	waiting, err := q.WaitingFor(ctx, teacher)
	if err != nil {
		return Planner{}, err
	}
	idx := map[int64]int{}
	for _, w := range waiting {
		i, ok := idx[w.TopicID]
		if !ok {
			i = len(out.Waiting)
			idx[w.TopicID] = i
			out.Waiting = append(out.Waiting, WaitingTopic{Topic: every[w.TopicID], Requests: []Waiting{}})
		}
		out.Waiting[i].Requests = append(out.Waiting[i].Requests, Waiting{ID: uuidString(w.ID), Student: Person{w.StudentClientID, name(w.FirstName, w.LastName)},
			Note: w.Note, CreatedAt: w.CreatedAt.Time.UTC()})
	}
	// The most asked first, then the longest waiting.
	sort.SliceStable(out.Waiting, func(i, j int) bool {
		a, b := out.Waiting[i], out.Waiting[j]
		if len(a.Requests) != len(b.Requests) {
			return len(a.Requests) > len(b.Requests)
		}
		return a.Requests[0].CreatedAt.Before(b.Requests[0].CreatedAt)
	})
	if out.Sessions, out.History, err = s.sessionsOf(ctx, q, teacher, every); err != nil {
		return Planner{}, err
	}
	reviews, err := q.ReviewsOf(ctx, teacher)
	if err != nil {
		return Planner{}, err
	}
	out.Reviews = reviewsOf(reviews)
	for i, r := range reviews {
		if i == 20 {
			break
		}
		out.Reviews.Recent = append(out.Reviews.Recent, Review{Rating: int(r.Rating), Feedback: r.Feedback, Topic: r.TopicName, At: r.RatedAt.Time.UTC()})
	}
	return out, nil
}

// OwnProfile is what support teachers change themselves.
type OwnProfile struct {
	Headline    string `json:"headline"`
	Bio         string `json:"bio"`
	Languages   string `json:"languages"`
	Room        string `json:"room"`
	MeetingLink string `json:"meeting_link"`
}

func (p *OwnProfile) check() error {
	var err error
	if p.Headline, err = trimmed(p.Headline, headlineMax, "the headline"); err != nil {
		return err
	}
	if p.Bio, err = trimmed(p.Bio, bioMax, "the about"); err != nil {
		return err
	}
	if p.Languages, err = trimmed(p.Languages, languagesMax, "the languages"); err != nil {
		return err
	}
	if p.Room, err = trimmed(p.Room, roomMax, "the room"); err != nil {
		return err
	}
	p.MeetingLink, err = checkLink(p.MeetingLink)
	return err
}

// supportTeacher begins every change a support teacher makes: it holds
// them first (people.HoldTeacher), so an account being joined to its HolliHop
// card is either changed before, or teacher becomes the card's id here and the
// change is made there. ErrForbidden when they don't give support lessons (any
// more).
func (s *Service) supportTeacher(ctx context.Context, tx pgx.Tx, q *supportdb.Queries, teacher *int32) (supportdb.GetSupportTeacherRow, error) {
	held, err := people.HoldTeacher(ctx, tx, *teacher)
	if errors.Is(err, people.ErrNotFound) {
		return supportdb.GetSupportTeacherRow{}, ErrForbidden
	}
	if err != nil {
		return supportdb.GetSupportTeacherRow{}, err
	}
	*teacher = held
	return givesSupport(ctx, q, held)
}

// givesSupport reads a support teacher who works and is on.
func givesSupport(ctx context.Context, q *supportdb.Queries, teacher int32) (supportdb.GetSupportTeacherRow, error) {
	t, err := q.GetSupportTeacher(ctx, teacher)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (!t.Employed || t.Ended)) {
		return t, ErrForbidden
	}
	return t, err
}

// SaveOwnProfile changes what a support teacher tells students about themselves.
func (s *Service) SaveOwnProfile(ctx context.Context, teacher int32, in OwnProfile) (Planner, error) {
	if err := in.check(); err != nil {
		return Planner{}, err
	}
	err := postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		if _, err := s.supportTeacher(ctx, tx, q, &teacher); err != nil {
			return err
		}
		return q.UpdateOwnProfile(ctx, supportdb.UpdateOwnProfileParams{TeacherID: teacher, Headline: in.Headline, Bio: in.Bio,
			Languages: in.Languages, Room: in.Room, MeetingLink: in.MeetingLink})
	})
	if err != nil {
		return Planner{}, err
	}
	return s.Planner(ctx, teacher)
}

// SaveOwnHours replaces a support teacher's weekly hours. Sessions already
// planned stay.
func (s *Service) SaveOwnHours(ctx context.Context, teacher int32, in []Window) (Planner, error) {
	raw, err := checkWindows(in)
	if err != nil {
		return Planner{}, err
	}
	err = postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		if _, err := s.supportTeacher(ctx, tx, q, &teacher); err != nil {
			return err
		}
		if _, err := q.LockSupportTeacher(ctx, teacher); err != nil {
			return err
		}
		return saveWindows(ctx, q, teacher, raw)
	})
	if err != nil {
		return Planner{}, err
	}
	return s.Planner(ctx, teacher)
}

// PlanInput is a session to plan.
type PlanInput struct {
	TopicID     int64     `json:"topic_id"`
	StartsAt    time.Time `json:"starts_at"`
	Minutes     int       `json:"minutes"`  // 0: the topic's
	Capacity    int       `json:"capacity"` // 0: the topic's
	Room        string    `json:"room"`
	MeetingLink string    `json:"meeting_link"`
	Note        string    `json:"note"`
	Open        bool      `json:"open"`
}

// PlanResult is the planner after planning, with how many waiting requests
// joined and how many stayed waiting because they were booked elsewhere then.
type PlanResult struct {
	Planner Planner `json:"planner"`
	Session string  `json:"session"`
	Joined  int     `json:"joined"`
	Clashed int     `json:"clashed"`
}

// Plan plans a session of a topic inside the teacher's hours, not over
// another of theirs, and books the requests waiting for it, oldest first,
// as long as seats are left; each student is told.
func (s *Service) Plan(ctx context.Context, teacher int32, in PlanInput) (PlanResult, error) {
	var out PlanResult
	err := postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		out = PlanResult{}
		t, err := s.supportTeacher(ctx, tx, q, &teacher)
		if err != nil {
			return err
		}
		if lock, err := q.LockSupportTeacher(ctx, teacher); err != nil {
			return err
		} else if lock.Ended { // switched off at the same moment
			return ErrForbidden
		}
		topic, err := q.GetTopic(ctx, in.TopicID)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && (!topic.Active || !teaches(t.Subjects, topic.Subject))) {
			return &InputError{"choose one of your topics"}
		}
		if err != nil {
			return err
		}
		if in.Minutes == 0 {
			in.Minutes = int(topic.Minutes)
		}
		if in.Capacity == 0 {
			in.Capacity = int(topic.Capacity)
		}
		if in.Minutes < 15 || in.Minutes > 180 {
			return &InputError{"a session is 15 to 180 minutes"}
		}
		if in.Capacity < 1 || in.Capacity > 50 {
			return &InputError{"a session has 1 to 50 seats"}
		}
		room, err := trimmed(in.Room, roomMax, "the room")
		if err != nil {
			return err
		}
		link, err := checkLink(in.MeetingLink)
		if err != nil {
			return err
		}
		note, err := trimmed(in.Note, sessionNoteMax, "the note")
		if err != nil {
			return err
		}
		now := s.now()
		start := in.StartsAt.Truncate(time.Minute)
		end := start.Add(time.Duration(in.Minutes) * time.Minute)
		if !start.After(now) || start.After(now.Add(planAhead)) {
			return &InputError{"a session starts in the next 60 days"}
		}
		hours, err := s.hours(ctx, q, []int32{teacher})
		if err != nil {
			return err
		}
		if !s.inHours(hours[teacher], start, end) {
			return &InputError{"that time is outside your weekly hours: add it to your hours first"}
		}
		clash, err := q.TeacherClash(ctx, supportdb.TeacherClashParams{TeacherID: teacher, StartsAt: ts(start), EndsAt: ts(end)})
		if err != nil {
			return err
		}
		if clash {
			return &StateError{CodeClash, "You have another session at that time."}
		}
		if room == "" {
			room = t.Room
		}
		if link == "" {
			link = t.MeetingLink
		}
		id, err := q.InsertSession(ctx, supportdb.InsertSessionParams{TeacherID: teacher, TopicID: in.TopicID, StartsAt: ts(start), EndsAt: ts(end),
			Capacity: int16(in.Capacity), Room: room, MeetingLink: link, Note: note, Open: in.Open}) //nolint:gosec // 1…50
		if err != nil {
			return err
		}
		out.Session = uuidString(id)
		waiting, err := q.WaitingForTopic(ctx, supportdb.WaitingForTopicParams{TeacherID: teacher, TopicID: in.TopicID})
		if err != nil {
			return err
		}
		for _, w := range waiting {
			if out.Joined >= in.Capacity {
				break
			}
			busy, err := q.StudentClash(ctx, supportdb.StudentClashParams{StudentClientID: w.StudentClientID, StartsAt: ts(start), EndsAt: ts(end), SessionID: id})
			if err != nil {
				return err
			}
			if busy {
				out.Clashed++
				continue
			}
			if err := q.BookRequest(ctx, supportdb.BookRequestParams{ID: w.ID, SessionID: id}); err != nil {
				return err
			}
			out.Joined++
			if err := s.notify(ctx, q, "student", w.StudentClientID, "Support lesson booked: "+topic.Name,
				s.when(start)+" with "+name(t.FirstName, t.LastName)+where(room, link)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return PlanResult{}, err
	}
	out.Planner, err = s.Planner(ctx, teacher)
	return out, err
}

// where is ", Room 7" or ", online", for a notification.
func where(room, link string) string {
	switch {
	case room != "":
		return ", " + roomText(room)
	case link != "":
		return ", online"
	}
	return ""
}

func roomText(room string) string {
	for _, r := range room {
		if r < '0' || r > '9' {
			return room
		}
	}
	return "Room " + room
}

// SessionChange is what a planned session's teacher changes.
type SessionChange struct {
	Capacity    int    `json:"capacity"`
	Room        string `json:"room"`
	MeetingLink string `json:"meeting_link"`
	Note        string `json:"note"`
	Open        bool   `json:"open"`
}

// sessionFor reads a session to change: the teacher's own, or, for an admin
// (teacher 0), one in their branches (canSee).
func (s *Service) sessionFor(ctx context.Context, q *supportdb.Queries, teacher int32, id string, canSee func(office int32) bool) (supportdb.GetSessionRow, error) {
	sid, ok := parseUUID(id)
	if !ok {
		return supportdb.GetSessionRow{}, ErrNotFound
	}
	row, err := q.GetSession(ctx, sid)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, ErrNotFound
	}
	if err != nil {
		return row, err
	}
	if (teacher != 0 && row.TeacherID != teacher) || (teacher == 0 && !canSee(row.OfficeID)) {
		return row, ErrNotFound
	}
	return row, nil
}

// ChangeSession changes a planned session's seats, room, link, note and
// whether new requests join it. Its students are told when the room, the
// link or the note changes.
func (s *Service) ChangeSession(ctx context.Context, teacher int32, id string, in SessionChange) (Planner, error) {
	room, err := trimmed(in.Room, roomMax, "the room")
	if err != nil {
		return Planner{}, err
	}
	link, err := checkLink(in.MeetingLink)
	if err != nil {
		return Planner{}, err
	}
	note, err := trimmed(in.Note, sessionNoteMax, "the note")
	if err != nil {
		return Planner{}, err
	}
	if in.Capacity < 1 || in.Capacity > 50 {
		return Planner{}, &InputError{"a session has 1 to 50 seats"}
	}
	err = postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		if _, err := s.supportTeacher(ctx, tx, q, &teacher); err != nil {
			return err
		}
		row, err := s.sessionFor(ctx, q, teacher, id, nil)
		if err != nil {
			return err
		}
		if row.Status != SessionScheduled {
			return &StateError{CodeClosed, "This session is over or cancelled."}
		}
		taken, err := q.SessionTaken(ctx, row.ID)
		if err != nil {
			return err
		}
		if in.Capacity < int(taken) {
			return &InputError{"more students are booked than that"}
		}
		if err := q.UpdateSession(ctx, supportdb.UpdateSessionParams{ID: row.ID, Capacity: int16(in.Capacity), Room: room, MeetingLink: link, //nolint:gosec // 1…50
			Note: note, Open: in.Open}); err != nil {
			return err
		}
		if room == row.Room && link == row.MeetingLink && note == row.Note {
			return nil
		}
		booked, err := q.BookedIn(ctx, row.ID)
		if err != nil {
			return err
		}
		for _, b := range booked {
			if err := s.notify(ctx, q, "student", b.StudentClientID, "Support lesson changed: "+row.TopicName,
				s.when(row.StartsAt.Time)+where(room, link)+". The details changed: have a look."); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Planner{}, err
	}
	return s.Planner(ctx, teacher)
}

// CompleteSession closes a session that has started: its booked students
// had it (the ones marked missed stay missed).
func (s *Service) CompleteSession(ctx context.Context, teacher int32, id string) (Planner, error) {
	err := postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		if _, err := s.supportTeacher(ctx, tx, q, &teacher); err != nil {
			return err
		}
		row, err := s.sessionFor(ctx, q, teacher, id, nil)
		if err != nil {
			return err
		}
		if row.Status != SessionScheduled || s.now().Before(row.StartsAt.Time) {
			return &StateError{CodeClosed, "A session is closed once it has started."}
		}
		if err := q.SetSessionStatus(ctx, supportdb.SetSessionStatusParams{ID: row.ID, Status: SessionDone}); err != nil {
			return err
		}
		return q.FinishBooked(ctx, row.ID)
	})
	if err != nil {
		return Planner{}, err
	}
	return s.Planner(ctx, teacher)
}

// cancelSession cancels a planned session; its booked requests wait for a
// new time again (or are cancelled, if the student asked again meanwhile)
// and the students are told.
func (s *Service) cancelSession(ctx context.Context, q *supportdb.Queries, row supportdb.GetSessionRow, by, reason string) error {
	if row.Status != SessionScheduled {
		return &StateError{CodeClosed, "This session is over or cancelled already."}
	}
	if err := q.SetSessionStatus(ctx, supportdb.SetSessionStatusParams{ID: row.ID, Status: SessionCancelled, CancelReason: reason}); err != nil {
		return err
	}
	booked, err := q.BookedIn(ctx, row.ID)
	if err != nil {
		return err
	}
	for _, b := range booked {
		again, err := q.HasWaiting(ctx, supportdb.HasWaitingParams{StudentClientID: b.StudentClientID, TeacherID: b.TeacherID, TopicID: b.TopicID})
		if err != nil {
			return err
		}
		body := s.when(row.StartsAt.Time) + " is cancelled. Your request waits for a new time."
		if again {
			err = q.CancelRequest(ctx, supportdb.CancelRequestParams{ID: b.ID, CancelledBy: optText(by), CancelReason: reason})
			body = s.when(row.StartsAt.Time) + " is cancelled."
		} else {
			err = q.BackToWaiting(ctx, b.ID)
		}
		if err != nil {
			return err
		}
		if reason != "" {
			body += " " + reason
		}
		if err := s.notify(ctx, q, "student", b.StudentClientID, "Support lesson cancelled: "+row.TopicName, body); err != nil {
			return err
		}
	}
	return nil
}

// CancelSession is a support teacher cancelling one of their sessions.
func (s *Service) CancelSession(ctx context.Context, teacher int32, id, reason string) (Planner, error) {
	reason, err := trimmed(reason, reasonMax, "the reason")
	if err != nil {
		return Planner{}, err
	}
	err = postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		if _, err := s.supportTeacher(ctx, tx, q, &teacher); err != nil {
			return err
		}
		row, err := s.sessionFor(ctx, q, teacher, id, nil)
		if err != nil {
			return err
		}
		return s.cancelSession(ctx, q, row, "teacher", reason)
	})
	if err != nil {
		return Planner{}, err
	}
	return s.Planner(ctx, teacher)
}

// teacherRequest reads one of the teacher's requests to change.
func teacherRequest(ctx context.Context, q *supportdb.Queries, teacher int32, id string) (supportdb.GetRequestRow, error) {
	rid, ok := parseUUID(id)
	if !ok {
		return supportdb.GetRequestRow{}, ErrNotFound
	}
	r, err := q.GetRequest(ctx, rid)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && r.TeacherID != teacher) {
		return r, ErrNotFound
	}
	return r, err
}

// CancelRequest is a support teacher turning down a waiting request, or
// taking a student out of a planned session; the student is told.
func (s *Service) CancelRequest(ctx context.Context, teacher int32, id, reason string) (Planner, error) {
	reason, err := trimmed(reason, reasonMax, "the reason")
	if err != nil {
		return Planner{}, err
	}
	err = postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		t, err := s.supportTeacher(ctx, tx, q, &teacher)
		if err != nil {
			return err
		}
		r, err := teacherRequest(ctx, q, teacher, id)
		if err != nil {
			return err
		}
		if r.Status != StatusWaiting && (r.Status != StatusBooked || r.SessionStatus.String != SessionScheduled) {
			return &StateError{CodeClosed, "This request can't be cancelled any more."}
		}
		if err := q.CancelRequest(ctx, supportdb.CancelRequestParams{ID: r.ID, CancelledBy: optText("teacher"), CancelReason: reason}); err != nil {
			return err
		}
		body := name(t.FirstName, t.LastName) + " cancelled it."
		if reason != "" {
			body = name(t.FirstName, t.LastName) + ": " + reason
		}
		return s.notify(ctx, q, "student", r.StudentClientID, "Support request cancelled: "+r.TopicName, body)
	})
	if err != nil {
		return Planner{}, err
	}
	return s.Planner(ctx, teacher)
}

// SetMissed marks a booked student as not having come (missed) or takes it
// back, from the session's start until a week after its end.
func (s *Service) SetMissed(ctx context.Context, teacher int32, id string, missed bool) (Planner, error) {
	err := postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		if _, err := s.supportTeacher(ctx, tx, q, &teacher); err != nil {
			return err
		}
		r, err := teacherRequest(ctx, q, teacher, id)
		if err != nil {
			return err
		}
		now := s.now()
		if !r.StartsAt.Valid || now.Before(r.StartsAt.Time) || now.After(r.EndsAt.Time.Add(missedWithin)) || r.SessionStatus.String == SessionCancelled {
			return &StateError{CodeClosed, "A student is marked as not come from the start of the lesson until a week after."}
		}
		var to string
		switch {
		case missed && (r.Status == StatusBooked || r.Status == StatusDone):
			to = StatusMissed
		case !missed && r.Status == StatusMissed && r.SessionStatus.String == SessionDone:
			to = StatusDone
		case !missed && r.Status == StatusMissed:
			to = StatusBooked
		default:
			return nil
		}
		return q.SetRequestStatus(ctx, supportdb.SetRequestStatusParams{ID: r.ID, Status: to})
	})
	if err != nil {
		return Planner{}, err
	}
	return s.Planner(ctx, teacher)
}

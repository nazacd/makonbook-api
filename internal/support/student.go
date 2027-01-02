package support

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/postgres"
	"github.com/nazacd/makonbook-api/internal/support/supportdb"
)

// The students' side (spec 36.3): the support teachers of their branches,
// asking for a topic, their requests, cancelling and rating.

// OpenSession is a planned session a new request would join now.
type OpenSession struct {
	ID        string    `json:"id"`
	TopicID   int64     `json:"topic_id"`
	StartsAt  time.Time `json:"starts_at"`
	EndsAt    time.Time `json:"ends_at"`
	SeatsLeft int       `json:"seats_left"`
}

// TeacherCard is a support teacher as students see them.
type TeacherCard struct {
	ID          int32         `json:"id"`
	Name        string        `json:"name"`
	PhotoURL    *string       `json:"photo_url"`
	Office      Office        `json:"office"`
	Headline    string        `json:"headline"`
	Bio         string        `json:"bio"`
	Subjects    []string      `json:"subjects"` // none: both
	Languages   string        `json:"languages"`
	Room        string        `json:"room"`
	NoticeHours int           `json:"notice_hours"`
	LessonsDone int           `json:"lessons_done"`
	Yours       bool          `json:"yours"`      // the support teacher of one of the student's own teachers: first in the list
	YoursWith   []Person      `json:"yours_with"` // those teachers
	Hours       []Window      `json:"hours"`
	Sessions    []OpenSession `json:"sessions"`
}

// RequestSession is the session a request is booked into.
type RequestSession struct {
	ID          string    `json:"id"`
	StartsAt    time.Time `json:"starts_at"`
	EndsAt      time.Time `json:"ends_at"`
	Room        string    `json:"room"`
	MeetingLink string    `json:"meeting_link"`
	Note        string    `json:"note"`
	Status      string    `json:"status"`
}

// TopicRef names a topic.
type TopicRef struct {
	ID      int64  `json:"id"`
	Subject string `json:"subject"`
	Name    string `json:"name"`
}

// StudentRequest is one of a student's requests.
type StudentRequest struct {
	ID          string          `json:"id"`
	Status      string          `json:"status"` // waiting | booked | done | missed | cancelled
	Teacher     Person          `json:"teacher"`
	Topic       TopicRef        `json:"topic"`
	Note        string          `json:"note"`
	CreatedAt   time.Time       `json:"created_at"`
	Session     *RequestSession `json:"session"`
	CanCancel   bool            `json:"can_cancel"`
	CancelUntil *time.Time      `json:"cancel_until"` // a booked one is cancelled online until then
	CancelledBy *string         `json:"cancelled_by"` // student | teacher | admin
	// CancelledByWho tells the two teachers apart: student | support_teacher |
	// teacher (who booked) | office.
	CancelledByWho *string `json:"cancelled_by_who"`
	BookedBy       *Person `json:"booked_by"` // the teacher who booked it (null: the student asked)
	CancelReason   string  `json:"cancel_reason"`
	Rating         *int    `json:"rating"`
	Feedback       string  `json:"feedback"`
	CanRate        bool    `json:"can_rate"`
}

// StudentView is a student's support page.
type StudentView struct {
	Teachers  []TeacherCard    `json:"teachers"`
	Topics    []Topic          `json:"topics"`
	Requests  []StudentRequest `json:"requests"`
	OpenLimit int              `json:"open_limit"`
}

func (s *Service) requestOf(r supportdb.StudentRequestsRow, now time.Time) StudentRequest {
	out := StudentRequest{ID: uuidString(r.ID), Status: r.Status, Teacher: Person{r.TeacherID, name(r.TeacherFirst, r.TeacherLast)},
		Topic: TopicRef{r.TopicID, r.Subject, r.TopicName}, Note: r.Note, CreatedAt: r.CreatedAt.Time.UTC(),
		CancelledBy: textPtr(r.CancelledBy), CancelReason: r.CancelReason, Feedback: r.Feedback}
	if r.SessionID.Valid && r.StartsAt.Valid {
		out.Session = &RequestSession{ID: uuidString(r.SessionID), StartsAt: r.StartsAt.Time.UTC(), EndsAt: r.EndsAt.Time.UTC(),
			Room: r.Room.String, MeetingLink: r.MeetingLink.String, Note: r.SessionNote.String, Status: r.SessionStatus.String}
	}
	if r.Rating.Valid {
		v := int(r.Rating.Int16)
		out.Rating = &v
	}
	out.CancelledByWho = whoCancelled(r.CancelledBy, r.CancelDetail)
	if r.BookedBy.Valid && r.Status != StatusWaiting {
		out.BookedBy = &Person{r.BookedBy.Int32, name(r.BookedFirst, r.BookedLast)}
	}
	switch r.Status {
	case StatusWaiting:
		out.CanCancel = true
	case StatusBooked:
		if out.Session != nil {
			until := out.Session.StartsAt.Add(-time.Duration(r.NoticeHours) * time.Hour)
			out.CancelUntil = &until
			out.CanCancel = now.Before(until)
		}
	case StatusDone:
		out.CanRate = !r.Rating.Valid && out.Session != nil && !now.Before(out.Session.EndsAt)
	}
	return out
}

// StudentView is everything a student's support page shows.
func (s *Service) StudentView(ctx context.Context, student int32) (StudentView, error) {
	q := supportdb.New(s.pool)
	if err := s.closeOldNow(ctx); err != nil {
		return StudentView{}, err
	}
	offices, err := q.StudentOffices(ctx, supportdb.StudentOfficesParams{StudentClientID: student, Today: s.today()})
	if err != nil {
		return StudentView{}, err
	}
	out := StudentView{Teachers: []TeacherCard{}, Requests: []StudentRequest{}, OpenLimit: OpenLimit}
	if out.Topics, err = s.topics(ctx, q); err != nil {
		return StudentView{}, err
	}
	with, own, err := s.ownSupport(ctx, q, student)
	if err != nil {
		return StudentView{}, err
	}
	rows, err := q.TeachersIn(ctx, supportdb.TeachersInParams{OfficeIds: offices, OwnIds: own})
	if err != nil {
		return StudentView{}, err
	}
	ids := make([]int32, len(rows))
	for i, r := range rows {
		ids[i] = r.TeacherID
	}
	hours, err := s.hours(ctx, q, ids)
	if err != nil {
		return StudentView{}, err
	}
	open, err := q.OpenSessions(ctx, supportdb.OpenSessionsParams{TeacherIds: ids, Now: ts(s.now())})
	if err != nil {
		return StudentView{}, err
	}
	sessions := map[int32][]OpenSession{}
	for _, o := range open {
		if left := int(o.Capacity) - int(o.Taken); left > 0 {
			sessions[o.TeacherID] = append(sessions[o.TeacherID], OpenSession{ID: uuidString(o.ID), TopicID: o.TopicID,
				StartsAt: o.StartsAt.Time.UTC(), EndsAt: o.EndsAt.Time.UTC(), SeatsLeft: left})
		}
	}
	for _, r := range rows {
		c := TeacherCard{ID: r.TeacherID, Name: name(r.FirstName, r.LastName), PhotoURL: teacherPhoto(r.PhotoID),
			Office: Office{r.OfficeID, r.OfficeName}, Headline: r.Headline, Bio: r.Bio, Subjects: r.Subjects, Languages: r.Languages,
			Room: r.Room, NoticeHours: int(r.NoticeHours), LessonsDone: int(r.LessonsDone), Hours: hours[r.TeacherID], Sessions: sessions[r.TeacherID],
			Yours: r.Own, YoursWith: with[r.TeacherID]}
		if c.YoursWith == nil {
			c.YoursWith = []Person{}
		}
		if c.Subjects == nil {
			c.Subjects = []string{}
		}
		if c.Hours == nil {
			c.Hours = []Window{}
		}
		if c.Sessions == nil {
			c.Sessions = []OpenSession{}
		}
		out.Teachers = append(out.Teachers, c)
	}
	reqs, err := q.StudentRequests(ctx, student)
	if err != nil {
		return StudentView{}, err
	}
	now := s.now()
	for _, r := range reqs {
		out.Requests = append(out.Requests, s.requestOf(r, now))
	}
	return out, nil
}

// ownSupport is the support teachers attached to a student's own teachers
// (43.2), with those teachers. They come first in the student's app, also
// when they work in another branch.
func (s *Service) ownSupport(ctx context.Context, q *supportdb.Queries, student int32) (with map[int32][]Person, ids []int32, err error) {
	rows, err := q.OwnSupport(ctx, supportdb.OwnSupportParams{StudentClientID: student, Today: s.today()})
	if err != nil {
		return nil, nil, err
	}
	with, ids = map[int32][]Person{}, []int32{}
	for _, r := range rows {
		if _, ok := with[r.SupportTeacherID]; !ok {
			ids = append(ids, r.SupportTeacherID)
		}
		with[r.SupportTeacherID] = append(with[r.SupportTeacherID], Person{r.TeacherID, name(r.FirstName, r.LastName)})
	}
	return with, ids, nil
}

// RequestInput is what a student asks for.
type RequestInput struct {
	TeacherID int32  `json:"teacher_id"`
	TopicID   int64  `json:"topic_id"`
	Note      string `json:"note"`
}

// Request asks a support teacher of the student's branch for a topic. It
// joins a planned session of the topic at once when one is open with a seat,
// far enough ahead and not at a time the student is booked elsewhere;
// otherwise it waits for the teacher to plan one.
func (s *Service) Request(ctx context.Context, student int32, in RequestInput) (StudentRequest, error) {
	note, err := trimmed(in.Note, noteMax, "the note")
	if err != nil {
		return StudentRequest{}, err
	}
	var id pgtype.UUID
	err = postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		// An account joined to its card since the student opened the page is
		// asked under the card's id.
		held, err := people.HoldTeacher(ctx, tx, in.TeacherID)
		if errors.Is(err, people.ErrNotFound) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		in.TeacherID = held
		if err := s.closeOld(ctx, q); err != nil {
			return err
		}
		lock, err := q.LockSupportTeacher(ctx, in.TeacherID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		t, err := q.GetSupportTeacher(ctx, in.TeacherID)
		if err != nil {
			return err
		}
		offices, err := q.StudentOffices(ctx, supportdb.StudentOfficesParams{StudentClientID: student, Today: s.today()})
		if err != nil {
			return err
		}
		_, own, err := s.ownSupport(ctx, q, student)
		if err != nil {
			return err
		}
		mine := slices.Contains(own, in.TeacherID)
		for _, o := range offices {
			mine = mine || o == t.OfficeID
		}
		if !lock.Active || !t.Employed || !mine {
			return ErrNotFound
		}
		topic, err := q.GetTopic(ctx, in.TopicID)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !topic.Active) {
			return &InputError{"choose one of the topics"}
		}
		if err != nil {
			return err
		}
		if !teaches(t.Subjects, topic.Subject) {
			return &InputError{"this teacher doesn't give lessons in that subject"}
		}
		if err := lockStudents(ctx, q, []int32{student}); err != nil {
			return err
		}
		now := s.now()
		dup, err := q.HasOpenRequest(ctx, supportdb.HasOpenRequestParams{StudentClientID: student, TeacherID: in.TeacherID, TopicID: in.TopicID, Now: ts(now)})
		if err != nil {
			return err
		}
		if dup {
			return &StateError{CodeRequested, "You have this topic with this teacher already."}
		}
		n, err := q.OpenRequestCount(ctx, supportdb.OpenRequestCountParams{StudentClientID: student, Now: ts(now)})
		if err != nil {
			return err
		}
		if n >= OpenLimit {
			return &StateError{CodeTooMany, "You have 5 requests open already. Cancel one, or wait until a lesson is over."}
		}
		// A planned session to join?
		var session pgtype.UUID
		var starts time.Time
		joinable, err := q.JoinableSessions(ctx, supportdb.JoinableSessionsParams{TeacherID: in.TeacherID, TopicID: in.TopicID,
			After: ts(now.Add(time.Duration(lock.NoticeHours) * time.Hour))})
		if err != nil {
			return err
		}
		for _, j := range joinable {
			if j.Taken >= int32(j.Capacity) {
				continue
			}
			clash, err := q.StudentClash(ctx, supportdb.StudentClashParams{StudentClientID: student, StartsAt: j.StartsAt, EndsAt: j.EndsAt, SessionID: j.ID})
			if err != nil {
				return err
			}
			if !clash {
				session, starts = j.ID, j.StartsAt.Time
				break
			}
		}
		status := StatusWaiting
		if session.Valid {
			status = StatusBooked
		}
		if id, err = q.InsertRequest(ctx, supportdb.InsertRequestParams{StudentClientID: student, TeacherID: in.TeacherID, TopicID: in.TopicID,
			Note: note, SessionID: session, Status: status}); err != nil {
			return err
		}
		who, err := q.StudentName(ctx, student)
		if err != nil {
			return err
		}
		if session.Valid {
			return s.notify(ctx, q, "teacher", in.TeacherID, name(who.FirstName, who.LastName)+" joined: "+topic.Name, s.when(starts))
		}
		body := name(who.FirstName, who.LastName)
		if note != "" {
			body += ": " + note
		}
		return s.notify(ctx, q, "teacher", in.TeacherID, "New support request: "+topic.Name, body)
	})
	if err != nil {
		return StudentRequest{}, err
	}
	return s.studentRequest(ctx, student, id)
}

func (s *Service) studentRequest(ctx context.Context, student int32, id pgtype.UUID) (StudentRequest, error) {
	rows, err := supportdb.New(s.pool).StudentRequests(ctx, student)
	if err != nil {
		return StudentRequest{}, err
	}
	for _, r := range rows {
		if r.ID == id {
			return s.requestOf(r, s.now()), nil
		}
	}
	return StudentRequest{}, ErrNotFound
}

// Cancel takes back a student's request: a waiting one at any time, a booked
// one until the teacher's notice before the session starts.
func (s *Service) Cancel(ctx context.Context, student int32, id, reason string) (StudentRequest, error) {
	rid, ok := parseUUID(id)
	if !ok {
		return StudentRequest{}, ErrNotFound
	}
	reason, err := trimmed(reason, reasonMax, "the reason")
	if err != nil {
		return StudentRequest{}, err
	}
	err = postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		place, err := q.RequestPlace(ctx, rid)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && place.StudentClientID != student) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := holdAll(ctx, tx, place.TeacherID); err != nil {
			return err
		}
		session, err := s.lockRequestSession(ctx, q, place.TeacherID, id)
		if err != nil {
			return err
		}
		r, err := q.GetRequest(ctx, rid)
		if err != nil {
			return err
		}
		if r.SessionID != session.ID { // planned or cancelled at this moment
			return postgres.ErrBusy
		}
		switch r.Status {
		case StatusWaiting:
		case StatusBooked:
			until := r.StartsAt.Time.Add(-time.Duration(r.NoticeHours) * time.Hour)
			if !s.now().Before(until) {
				return &StateError{CodeTooLate, "It's too close to the lesson to cancel online. Tell your support teacher instead."}
			}
		default:
			return &StateError{CodeClosed, "This request can't be cancelled any more."}
		}
		if err := q.CancelRequest(ctx, supportdb.CancelRequestParams{ID: rid, CancelledBy: optText("student"), CancelReason: reason}); err != nil {
			return err
		}
		who, err := q.StudentName(ctx, student)
		if err != nil {
			return err
		}
		body := name(who.FirstName, who.LastName) + ", " + r.TopicName
		if r.Status == StatusBooked {
			body += ", " + s.when(r.StartsAt.Time)
		}
		if reason != "" {
			body += ": " + reason
		}
		if r.Status == StatusBooked {
			if ended, err := s.leaves(ctx, q, r, session, byStudent, reason, ""); err != nil {
				return err
			} else if ended {
				body += ". Nobody is left, so the lesson is cancelled."
			}
		}
		return s.notify(ctx, q, "teacher", r.TeacherID, "Support request cancelled", body)
	})
	if err != nil {
		return StudentRequest{}, err
	}
	return s.studentRequest(ctx, student, rid)
}

// RateInput is a student's private rating of a lesson they had.
type RateInput struct {
	Rating   int    `json:"rating"`
	Feedback string `json:"feedback"`
}

// Rate keeps a student's rating of a lesson they had, once. Only the office
// reads it with the student's name; the teacher sees it without.
func (s *Service) Rate(ctx context.Context, student int32, id string, in RateInput) (StudentRequest, error) {
	rid, ok := parseUUID(id)
	if !ok {
		return StudentRequest{}, ErrNotFound
	}
	if in.Rating < 1 || in.Rating > 5 {
		return StudentRequest{}, &InputError{"the rating is 1 to 5"}
	}
	feedback, err := trimmed(in.Feedback, feedbackMax, "the comment")
	if err != nil {
		return StudentRequest{}, err
	}
	err = postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		if err := s.closeOld(ctx, q); err != nil {
			return err
		}
		r, err := q.GetRequest(ctx, rid)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && r.StudentClientID != student) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if r.Status != StatusDone || r.Rating.Valid || !r.EndsAt.Valid || s.now().Before(r.EndsAt.Time) {
			return &StateError{CodeClosed, "A lesson is rated once, after you had it."}
		}
		return q.RateRequest(ctx, supportdb.RateRequestParams{ID: rid, Rating: pgtype.Int2{Int16: int16(in.Rating), Valid: true}, Feedback: feedback}) //nolint:gosec // 1…5
	})
	if err != nil {
		return StudentRequest{}, err
	}
	return s.studentRequest(ctx, student, rid)
}

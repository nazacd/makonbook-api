package exams

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/exams/examsdb"
)

// The teachers' side (spec 35.3): a group's teachers check its papers, the
// teacher who keeps the room checks every paper of the sitting. The sheet
// opens when the sitting ends: each paper's answers are typed, each paper
// is marked checked, absent, late or annulled; what changes after typing is
// kept in a journal. After publication a paper is corrected with a reason.

// TeacherSession is a sitting in a teacher's list.
type TeacherSession struct {
	Session
	Exam   ExamRef `json:"exam"`
	Keeper bool    `json:"keeper"` // keeps the room: every paper is theirs
	Mine   Counts  `json:"mine"`   // the papers theirs to check (Counts: every paper)
	Open   bool    `json:"open"`   // the sheet takes answers: over and not published
}

// Sheet is a sitting's papers for a teacher.
type Sheet struct {
	TeacherSession
	Questions int         `json:"questions"`
	Key       []KeyItem   `json:"key"`   // once the sitting is over
	Seats     []SheetSeat `json:"seats"` // theirs
	Changes   []Change    `json:"changes"`
}

// SheetSeat is a paper with each question's mark: right, wrong or skipped.
type SheetSeat struct {
	Seat
	Marks []string `json:"marks"`
}

// Change is a line of the journal.
type Change struct {
	SeatID int64     `json:"seat_id"`
	Field  string    `json:"field"` // a question's number, or "status"
	Old    string    `json:"old"`
	New    string    `json:"new"`
	Reason string    `json:"reason"`
	By     string    `json:"by"`
	At     time.Time `json:"at"`
}

// teacher is who checks papers: their groups, and their name for the journal.
type teacher struct {
	id     int32
	name   string
	groups map[int32]bool
}

func (s *Service) teacherOf(ctx context.Context, q *examsdb.Queries, id int32) (teacher, error) {
	t := teacher{id: id, groups: map[int32]bool{}}
	n, err := q.TeacherName(ctx, id)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return t, err
	}
	t.name = strings.TrimSpace(n.FirstName + " " + n.LastName)
	if t.name == "" {
		t.name = "Teacher " + strconv.Itoa(int(id))
	}
	ids, err := q.TaughtGroupIDs(ctx, id)
	if err != nil {
		return t, err
	}
	for _, g := range ids {
		t.groups[g] = true
	}
	return t, nil
}

func (t teacher) groupList() []int32 {
	out := make([]int32, 0, len(t.groups))
	for g := range t.groups {
		out = append(out, g)
	}
	return out
}

func sessionsRowBase(r examsdb.SessionsByIDRow) examsdb.ExamSession {
	return examsdb.ExamSession{ID: r.ID, ExamID: r.ExamID, Subject: r.Subject, Retake: r.Retake, TestID: r.TestID, StartsAt: r.StartsAt,
		Minutes: r.Minutes, Room: r.Room, TeacherID: r.TeacherID, PublishAt: r.PublishAt, PublishedAt: r.PublishedAt, PublishedBy: r.PublishedBy}
}

// teacherSessions are these sittings as t sees them; one with nothing of
// theirs is left out.
func (s *Service) teacherSessions(ctx context.Context, q *examsdb.Queries, t teacher, ids []pgtype.UUID) ([]TeacherSession, error) {
	out := []TeacherSession{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.SessionsByID(ctx, ids)
	if err != nil {
		return nil, err
	}
	seats, err := q.SeatsOfSessions(ctx, ids)
	if err != nil {
		return nil, err
	}
	all, mine := map[string]*Counts{}, map[string]*Counts{}
	for _, r := range rows {
		all[uuidString(r.ID)], mine[uuidString(r.ID)] = &Counts{}, &Counts{}
	}
	add := func(c *Counts, status string, entered bool) {
		c.Seats++
		switch status {
		case StatusPending:
			c.Pending++
			if entered {
				c.Entered++
			}
		case StatusChecked:
			c.Checked++
		case StatusAbsent:
			c.Absent++
		case StatusLate:
			c.Late++
		case StatusAnnulled:
			c.Annulled++
		}
	}
	keeper := map[string]bool{}
	for _, r := range rows {
		keeper[uuidString(r.ID)] = r.TeacherID.Valid && r.TeacherID.Int32 == t.id
	}
	for _, st := range seats {
		id := uuidString(st.SessionID)
		add(all[id], st.Status, st.Entered)
		if keeper[id] || t.groups[st.GroupID] {
			add(mine[id], st.Status, st.Entered)
		}
	}
	now := s.now()
	for _, r := range rows {
		id := uuidString(r.ID)
		if !keeper[id] && mine[id].Seats == 0 {
			continue
		}
		ts := TeacherSession{Session: sessionFrom(sessionsRowBase(r), r.TestCode, r.TeacherName, *all[id], now),
			Exam:   ExamRef{ID: uuidString(r.ExamID), Kind: r.Kind, AcademicYear: r.AcademicYear, Title: r.ExamTitle},
			Keeper: keeper[id], Mine: *mine[id]}
		ts.Open = !now.Before(ts.EndsAt) && ts.PublishedAt == nil
		out = append(out, ts)
	}
	return out, nil
}

// TeacherSessions lists the sittings with papers the teacher checks, newest first.
func (s *Service) TeacherSessions(ctx context.Context, teacherID int32) ([]TeacherSession, error) {
	q := examsdb.New(s.pool)
	t, err := s.teacherOf(ctx, q, teacherID)
	if err != nil {
		return nil, err
	}
	ids, err := q.TeacherSessions(ctx, examsdb.TeacherSessionsParams{TeacherID: pgtype.Int4{Int32: t.id, Valid: true}, GroupIds: t.groupList()})
	if err != nil {
		return nil, err
	}
	return s.teacherSessions(ctx, q, t, ids)
}

// Sheet is a sitting's papers that are the teacher's; ErrNotFound when none is.
func (s *Service) Sheet(ctx context.Context, teacherID int32, id string) (Sheet, error) {
	q := examsdb.New(s.pool)
	t, err := s.teacherOf(ctx, q, teacherID)
	if err != nil {
		return Sheet{}, err
	}
	return s.sheet(ctx, q, t, id)
}

func (s *Service) sheet(ctx context.Context, q *examsdb.Queries, t teacher, id string) (Sheet, error) {
	u, ok := parseUUID(id)
	if !ok {
		return Sheet{}, ErrNotFound
	}
	list, err := s.teacherSessions(ctx, q, t, []pgtype.UUID{u})
	if err != nil {
		return Sheet{}, err
	}
	if len(list) == 0 {
		return Sheet{}, ErrNotFound
	}
	out := Sheet{TeacherSession: list[0], Key: []KeyItem{}, Seats: []SheetSeat{}, Changes: []Change{}}
	row, err := q.GetSession(ctx, u)
	if err != nil {
		return out, err
	}
	var p paper
	if !s.now().Before(out.EndsAt) {
		if p, _, err = s.paperOf(ctx, q, row.TestID, row.Subject); err != nil {
			return out, err
		}
		out.Key = p.key()
		out.Questions = len(p)
	} else {
		qs, err := q.SubjectQuestions(ctx, examsdb.SubjectQuestionsParams{TestID: row.TestID, Subject: row.Subject})
		if err != nil {
			return out, err
		}
		out.Questions = len(qs)
	}
	seats, err := q.SessionSeats(ctx, u)
	if err != nil {
		return out, err
	}
	mine := map[int64]bool{}
	for _, r := range seats {
		if !out.Keeper && !t.groups[r.GroupID] {
			continue
		}
		mine[r.ID] = true
		ss := SheetSeat{Seat: seatFrom(r, row.Subject), Marks: []string{}}
		if p != nil {
			ss.Marks, _ = p.marks(ss.Answers)
		}
		out.Seats = append(out.Seats, ss)
	}
	changes, err := q.SessionChanges(ctx, u)
	if err != nil {
		return out, err
	}
	for _, c := range changes {
		if mine[c.SeatID] {
			out.Changes = append(out.Changes, Change{SeatID: c.SeatID, Field: c.Field, Old: c.OldValue, New: c.NewValue, Reason: c.Reason,
				By: c.ChangedBy, At: c.ChangedAt.Time.UTC()})
		}
	}
	return out, nil
}

// SeatInput is a paper as the teacher typed it.
type SeatInput struct {
	ID      int64             `json:"id"`
	Answers map[string]string `json:"answers"`
	Status  string            `json:"status"`
	Reason  string            `json:"reason"`
}

// sitting locks a sitting the teacher may type into: over, not published.
func (s *Service) sitting(ctx context.Context, q *examsdb.Queries, id string, published bool) (examsdb.GetSessionRow, error) {
	u, ok := parseUUID(id)
	if !ok {
		return examsdb.GetSessionRow{}, ErrNotFound
	}
	if _, err := q.LockSession(ctx, u); errors.Is(err, pgx.ErrNoRows) {
		return examsdb.GetSessionRow{}, ErrNotFound
	} else if err != nil {
		return examsdb.GetSessionRow{}, err
	}
	row, err := q.GetSession(ctx, u)
	if err != nil {
		return row, err
	}
	end := row.StartsAt.Time.Add(time.Duration(row.Minutes) * time.Minute)
	switch {
	case s.now().Before(end):
		return row, &StateError{CodeNotOver, "The sheet opens when the exam is over."}
	case row.PublishedAt.Valid && !published:
		return row, &StateError{CodePublished, "The results are published: correct a paper instead."}
	case !row.PublishedAt.Valid && published:
		return row, &StateError{CodeNotPublished, "The results aren't published yet: use the answer sheet."}
	}
	return row, nil
}

// SaveSheet saves the papers the teacher typed: each one's answers and
// status. A paper whose answers were typed before has each changed answer
// journalled, and so has every status change; annulled takes a reason; a
// blank paper marked checked counts as typed, every question skipped.
func (s *Service) SaveSheet(ctx context.Context, teacherID int32, id string, in []SeatInput) (Sheet, error) {
	var t teacher
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := examsdb.New(tx)
		var err error
		if t, err = s.teacherOf(ctx, q, teacherID); err != nil {
			return err
		}
		row, err := s.sitting(ctx, q, id, false)
		if err != nil {
			return err
		}
		keeper := row.TeacherID.Valid && row.TeacherID.Int32 == t.id
		p, _, err := s.paperOf(ctx, q, row.TestID, row.Subject)
		if err != nil {
			return err
		}
		seats, err := q.SessionSeats(ctx, row.ID)
		if err != nil {
			return err
		}
		byID := map[int64]examsdb.SessionSeatsRow{}
		for _, r := range seats {
			if keeper || t.groups[r.GroupID] {
				byID[r.ID] = r
			}
		}
		now := s.now()
		for _, inp := range in {
			cur, ok := byID[inp.ID]
			if !ok {
				return ErrForbidden
			}
			name := strings.TrimSpace(cur.FirstName + " " + cur.LastName)
			status, reason := inp.Status, strings.TrimSpace(inp.Reason)
			if !statuses[status] {
				return &InputError{name + ": the status is pending, checked, absent, late or annulled"}
			}
			if status != StatusAnnulled {
				reason = ""
			} else if reason == "" {
				return &InputError{name + ": write why the paper is annulled"}
			}
			if len([]rune(reason)) > reasonMax {
				return &InputError{name + ": the reason is 300 characters at most"}
			}
			answers := clean(inp.Answers, len(p))
			old := answersOf(cur.Answers)
			answersChanged := !sameAnswers(old, answers)
			statusChanged := status != cur.Status || reason != cur.Reason
			if !answersChanged && !statusChanged {
				continue
			}
			if answersChanged && cur.EnteredAt.Valid {
				if err := journalAnswers(ctx, q, cur.ID, old, answers, "", t.name); err != nil {
					return err
				}
			}
			if statusChanged {
				if err := q.InsertChange(ctx, examsdb.InsertChangeParams{SeatID: cur.ID, Field: "status", OldValue: cur.Status, NewValue: status, Reason: reason, ChangedBy: t.name}); err != nil {
					return err
				}
			}
			upd := examsdb.UpdateSeatParams{ID: cur.ID, Status: status, Reason: reason,
				EnteredBy: cur.EnteredBy, EnteredAt: cur.EnteredAt, CheckedBy: cur.CheckedBy, CheckedAt: cur.CheckedAt}
			if upd.Answers, err = json.Marshal(answers); err != nil {
				return err
			}
			if !cur.EnteredAt.Valid && (len(answers) > 0 || status == StatusChecked) {
				upd.EnteredBy, upd.EnteredAt = optText(t.name), ts(now)
			}
			if status == StatusChecked {
				if statusChanged || answersChanged {
					upd.CheckedBy, upd.CheckedAt = optText(t.name), ts(now)
				}
			} else {
				upd.CheckedBy, upd.CheckedAt = pgtype.Text{}, pgtype.Timestamptz{}
			}
			if scored(status, upd.EnteredAt.Valid) {
				_, right := p.marks(answers)
				upd.Correct, upd.Total = int2(right), int2(len(p))
			}
			if err := q.UpdateSeat(ctx, upd); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Sheet{}, err
	}
	return s.sheet(ctx, examsdb.New(s.pool), t, id)
}

// CheckEntered marks the teacher's typed, pending papers checked.
func (s *Service) CheckEntered(ctx context.Context, teacherID int32, id string) (Sheet, error) {
	var t teacher
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := examsdb.New(tx)
		var err error
		if t, err = s.teacherOf(ctx, q, teacherID); err != nil {
			return err
		}
		row, err := s.sitting(ctx, q, id, false)
		if err != nil {
			return err
		}
		keeper := row.TeacherID.Valid && row.TeacherID.Int32 == t.id
		seats, err := q.SessionSeats(ctx, row.ID)
		if err != nil {
			return err
		}
		now := s.now()
		for _, r := range seats {
			if (!keeper && !t.groups[r.GroupID]) || r.Status != StatusPending || !r.EnteredAt.Valid {
				continue
			}
			if err := q.InsertChange(ctx, examsdb.InsertChangeParams{SeatID: r.ID, Field: "status", OldValue: r.Status, NewValue: StatusChecked, ChangedBy: t.name}); err != nil {
				return err
			}
			if err := q.UpdateSeat(ctx, examsdb.UpdateSeatParams{ID: r.ID, Answers: r.Answers, Correct: r.Correct, Total: r.Total, Status: StatusChecked,
				EnteredBy: r.EnteredBy, EnteredAt: r.EnteredAt, CheckedBy: optText(t.name), CheckedAt: ts(now)}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Sheet{}, err
	}
	return s.sheet(ctx, examsdb.New(s.pool), t, id)
}

func sameAnswers(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func journalAnswers(ctx context.Context, q *examsdb.Queries, seat int64, old, answers map[string]string, reason, by string) error {
	keys := map[string]bool{}
	for k := range old {
		keys[k] = true
	}
	for k := range answers {
		keys[k] = true
	}
	nums := make([]int, 0, len(keys))
	for k := range keys {
		n, _ := strconv.Atoi(k)
		nums = append(nums, n)
	}
	sort.Ints(nums)
	for _, n := range nums {
		k := strconv.Itoa(n)
		if old[k] == answers[k] {
			continue
		}
		if err := q.InsertChange(ctx, examsdb.InsertChangeParams{SeatID: seat, Field: k, OldValue: old[k], NewValue: answers[k], Reason: reason, ChangedBy: by}); err != nil {
			return err
		}
	}
	return nil
}

// CorrectionInput is a published paper corrected.
type CorrectionInput struct {
	Answers map[string]string `json:"answers"`
	Status  string            `json:"status"` // checked | absent | late | annulled
	Reason  string            `json:"reason"`
}

// Correct corrects a published paper: the reason goes to the journal, the
// term grade follows, the student is told, and an open re-check of the
// paper is answered with the reason (accepted).
func (s *Service) Correct(ctx context.Context, teacherID int32, seatID int64, in CorrectionInput) (Sheet, error) {
	var t teacher
	var sessionID string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := examsdb.New(tx)
		var err error
		if t, err = s.teacherOf(ctx, q, teacherID); err != nil {
			return err
		}
		seat, err := q.SeatWithSession(ctx, seatID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		keeper := seat.TeacherID.Valid && seat.TeacherID.Int32 == t.id
		if !keeper && !t.groups[seat.GroupID] {
			return ErrNotFound
		}
		sessionID = uuidString(seat.SessionID)
		row, err := s.sitting(ctx, q, sessionID, true)
		if err != nil {
			return err
		}
		cur, err := q.LockSeat(ctx, seatID)
		if err != nil {
			return err
		}
		reason := strings.TrimSpace(in.Reason)
		if reason == "" {
			return &InputError{"write the reason for the correction"}
		}
		if len([]rune(reason)) > reasonMax {
			return &InputError{"the reason is 300 characters at most"}
		}
		if !statuses[in.Status] || in.Status == StatusPending {
			return &InputError{"the status is checked, absent, late or annulled"}
		}
		p, _, err := s.paperOf(ctx, q, row.TestID, row.Subject)
		if err != nil {
			return err
		}
		answers := clean(in.Answers, len(p))
		old := answersOf(cur.Answers)
		if sameAnswers(old, answers) && in.Status == cur.Status {
			return &InputError{"nothing changed"}
		}
		if err := journalAnswers(ctx, q, cur.ID, old, answers, reason, t.name); err != nil {
			return err
		}
		if in.Status != cur.Status {
			if err := q.InsertChange(ctx, examsdb.InsertChangeParams{SeatID: cur.ID, Field: "status", OldValue: cur.Status, NewValue: in.Status, Reason: reason, ChangedBy: t.name}); err != nil {
				return err
			}
		}
		now := s.now()
		upd := examsdb.UpdateSeatParams{ID: cur.ID, Status: in.Status, EnteredBy: cur.EnteredBy, EnteredAt: cur.EnteredAt}
		if in.Status == StatusAnnulled {
			upd.Reason = reason
		}
		if upd.Answers, err = json.Marshal(answers); err != nil {
			return err
		}
		if !upd.EnteredAt.Valid {
			upd.EnteredBy, upd.EnteredAt = optText(t.name), ts(now)
		}
		if in.Status == StatusChecked {
			upd.CheckedBy, upd.CheckedAt = optText(t.name), ts(now)
			_, right := p.marks(answers)
			upd.Correct, upd.Total = int2(right), int2(len(p))
		}
		if err := q.UpdateSeat(ctx, upd); err != nil {
			return err
		}
		label := what(row.Kind, row.Subject, row.Retake)
		body := "Your paper is now marked " + in.Status + ": " + reason
		if in.Status == StatusChecked {
			if err := s.grade(ctx, q, row, cur.StudentClientID, cur.GroupID, upd.Correct, upd.Total); err != nil {
				return err
			}
			if r := resultOf(row.Subject, upd.Correct, upd.Total); r != nil {
				body = resultText(*r)
			}
		} else if err := s.ungrade(ctx, q, row, cur.ID, cur.StudentClientID, cur.GroupID); err != nil {
			return err
		}
		appeal, err := q.OpenAppealOfSeat(ctx, cur.ID)
		switch {
		case err == nil:
			if err := q.ResolveAppeal(ctx, examsdb.ResolveAppealParams{ID: appeal.ID, Status: "accepted", Response: reason, ResolvedBy: optText(t.name)}); err != nil {
				return err
			}
			return s.notify(ctx, q, "student", cur.StudentClientID, "Re-check answered: "+label, "Your result was changed. "+reason, seatLink(cur.ID))
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		return s.notify(ctx, q, "student", cur.StudentClientID, "Result corrected: "+label, body, seatLink(cur.ID))
	})
	if err != nil {
		return Sheet{}, err
	}
	return s.sheet(ctx, examsdb.New(s.pool), t, sessionID)
}

// Re-checks ------------------------------------------------------------------------

// TeacherAppeal is a re-check for the teacher to answer.
type TeacherAppeal struct {
	ID        int64  `json:"id"`
	SeatID    int64  `json:"seat_id"`
	SessionID string `json:"session_id"`
	Student   struct {
		ClientID  int32  `json:"client_id"`
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
	} `json:"student"`
	GroupName  string     `json:"group_name"`
	Exam       ExamRef    `json:"exam"`
	Subject    string     `json:"subject"`
	Retake     bool       `json:"retake"`
	Result     *Result    `json:"result"`
	Reason     string     `json:"reason"`
	Status     string     `json:"status"` // open | accepted | rejected
	Response   string     `json:"response"`
	ResolvedBy *string    `json:"resolved_by"`
	CreatedAt  time.Time  `json:"created_at"`
	ResolvedAt *time.Time `json:"resolved_at"`
}

// Appeals lists the re-checks of the teacher's papers, open first.
func (s *Service) Appeals(ctx context.Context, teacherID int32) ([]TeacherAppeal, error) {
	q := examsdb.New(s.pool)
	t, err := s.teacherOf(ctx, q, teacherID)
	if err != nil {
		return nil, err
	}
	rows, err := q.TeacherAppeals(ctx, examsdb.TeacherAppealsParams{GroupIds: t.groupList(), TeacherID: pgtype.Int4{Int32: t.id, Valid: true}})
	if err != nil {
		return nil, err
	}
	out := make([]TeacherAppeal, 0, len(rows))
	for _, r := range rows {
		a := TeacherAppeal{ID: r.ID, SeatID: r.SeatID, SessionID: uuidString(r.SessionID), GroupName: r.GroupName,
			Exam: ExamRef{Kind: r.Kind, AcademicYear: r.AcademicYear, Title: r.ExamTitle}, Subject: r.Subject, Retake: r.Retake,
			Reason: r.Reason, Status: r.Status, Response: r.Response, ResolvedBy: textPtr(r.ResolvedBy),
			CreatedAt: r.CreatedAt.Time.UTC(), ResolvedAt: timePtr(r.ResolvedAt)}
		a.Student.ClientID, a.Student.FirstName, a.Student.LastName = r.StudentClientID, r.FirstName, r.LastName
		if r.SeatStatus == StatusChecked {
			a.Result = resultOf(r.Subject, r.Correct, r.Total)
		}
		out = append(out, a)
	}
	return out, nil
}

// KeepResult answers a re-check: the result stays, and why.
func (s *Service) KeepResult(ctx context.Context, teacherID int32, id int64, response string) error {
	response = strings.TrimSpace(response)
	if response == "" {
		return &InputError{"write the answer to the student"}
	}
	if len([]rune(response)) > appealMax {
		return &InputError{"the answer is 1000 characters at most"}
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := examsdb.New(tx)
		t, err := s.teacherOf(ctx, q, teacherID)
		if err != nil {
			return err
		}
		a, err := q.LockAppeal(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		seat, err := q.SeatWithSession(ctx, a.SeatID)
		if err != nil {
			return err
		}
		if (!seat.TeacherID.Valid || seat.TeacherID.Int32 != t.id) && !t.groups[seat.GroupID] {
			return ErrNotFound
		}
		if a.Status != "open" {
			return &StateError{CodeAppealDone, "This re-check is answered already."}
		}
		if err := q.ResolveAppeal(ctx, examsdb.ResolveAppealParams{ID: a.ID, Status: "rejected", Response: response, ResolvedBy: optText(t.name)}); err != nil {
			return err
		}
		return s.notify(ctx, q, "student", seat.StudentClientID, "Re-check answered: "+what(seat.Kind, seat.Subject, seat.Retake),
			"Your result stays the same. "+response, seatLink(seat.ID))
	})
}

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
	"github.com/nazacd/makonbook-api/internal/platform/scope"
)

// The answer sheet (spec 35.3, D59): the examiners type the papers in the
// admin panel, every paper of a sitting. The sheet opens when the sitting
// ends: each paper's answers are typed, each paper is marked checked,
// absent, late or annulled; what changes after typing is kept in a journal.
// After publication a paper is corrected with a reason. Teachers don't see
// the papers.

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

// SeatAppeal is a paper's re-check (spec 35.6).
type SeatAppeal struct {
	ID         int64      `json:"id"`
	Reason     string     `json:"reason"`
	Status     string     `json:"status"` // open | accepted | rejected
	Response   string     `json:"response"`
	ResolvedBy *string    `json:"resolved_by"`
	CreatedAt  time.Time  `json:"created_at"`
	ResolvedAt *time.Time `json:"resolved_at"`
}

// SeatInput is a paper as the examiner typed it.
type SeatInput struct {
	ID      int64             `json:"id"`
	Answers map[string]string `json:"answers"`
	Status  string            `json:"status"`
	Reason  string            `json:"reason"`
}

// sitting locks a sitting the sheet may change: over, and published or
// not as asked.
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

// SaveSheet saves the papers the examiner (by) typed: each one's answers
// and status. A paper whose answers were typed before has each changed
// answer journalled, and so has every status change; annulled takes a
// reason; a blank paper marked checked counts as typed, every question
// skipped.
func (s *Service) SaveSheet(ctx context.Context, sc scope.Offices, by, id string, in []SeatInput) (SessionDetail, error) {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := examsdb.New(tx)
		if _, err := s.sessionFor(ctx, q, sc, id, true); err != nil {
			return err
		}
		row, err := s.sitting(ctx, q, id, false)
		if err != nil {
			return err
		}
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
			byID[r.ID] = r
		}
		now := s.now()
		for _, inp := range in {
			cur, ok := byID[inp.ID]
			if !ok {
				return &InputError{"a paper isn't this sitting's"}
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
				if err := journalAnswers(ctx, q, cur.ID, old, answers, "", by); err != nil {
					return err
				}
			}
			if statusChanged {
				if err := q.InsertChange(ctx, examsdb.InsertChangeParams{SeatID: cur.ID, Field: "status", OldValue: cur.Status, NewValue: status, Reason: reason, ChangedBy: by}); err != nil {
					return err
				}
			}
			upd := examsdb.UpdateSeatParams{ID: cur.ID, Status: status, Reason: reason,
				EnteredBy: cur.EnteredBy, EnteredAt: cur.EnteredAt, CheckedBy: cur.CheckedBy, CheckedAt: cur.CheckedAt}
			if upd.Answers, err = json.Marshal(answers); err != nil {
				return err
			}
			if !cur.EnteredAt.Valid && (len(answers) > 0 || status == StatusChecked) {
				upd.EnteredBy, upd.EnteredAt = optText(by), ts(now)
			}
			if status == StatusChecked {
				if statusChanged || answersChanged {
					upd.CheckedBy, upd.CheckedAt = optText(by), ts(now)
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
		return SessionDetail{}, err
	}
	return s.SessionDetail(ctx, sc, id)
}

// CheckEntered marks the sitting's typed, pending papers checked.
func (s *Service) CheckEntered(ctx context.Context, sc scope.Offices, by, id string) (SessionDetail, error) {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := examsdb.New(tx)
		if _, err := s.sessionFor(ctx, q, sc, id, true); err != nil {
			return err
		}
		row, err := s.sitting(ctx, q, id, false)
		if err != nil {
			return err
		}
		seats, err := q.SessionSeats(ctx, row.ID)
		if err != nil {
			return err
		}
		now := s.now()
		for _, r := range seats {
			if r.Status != StatusPending || !r.EnteredAt.Valid {
				continue
			}
			if err := q.InsertChange(ctx, examsdb.InsertChangeParams{SeatID: r.ID, Field: "status", OldValue: r.Status, NewValue: StatusChecked, ChangedBy: by}); err != nil {
				return err
			}
			if err := q.UpdateSeat(ctx, examsdb.UpdateSeatParams{ID: r.ID, Answers: r.Answers, Correct: r.Correct, Total: r.Total, Status: StatusChecked,
				EnteredBy: r.EnteredBy, EnteredAt: r.EnteredAt, CheckedBy: optText(by), CheckedAt: ts(now)}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return SessionDetail{}, err
	}
	return s.SessionDetail(ctx, sc, id)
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
func (s *Service) Correct(ctx context.Context, sc scope.Offices, by string, seatID int64, in CorrectionInput) (SessionDetail, error) {
	var sessionID string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := examsdb.New(tx)
		seat, err := q.SeatWithSession(ctx, seatID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		sessionID = uuidString(seat.SessionID)
		if _, err := s.sessionFor(ctx, q, sc, sessionID, true); err != nil {
			return err
		}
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
		if err := journalAnswers(ctx, q, cur.ID, old, answers, reason, by); err != nil {
			return err
		}
		if in.Status != cur.Status {
			if err := q.InsertChange(ctx, examsdb.InsertChangeParams{SeatID: cur.ID, Field: "status", OldValue: cur.Status, NewValue: in.Status, Reason: reason, ChangedBy: by}); err != nil {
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
			upd.EnteredBy, upd.EnteredAt = optText(by), ts(now)
		}
		if in.Status == StatusChecked {
			upd.CheckedBy, upd.CheckedAt = optText(by), ts(now)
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
			if err := q.ResolveAppeal(ctx, examsdb.ResolveAppealParams{ID: appeal.ID, Status: "accepted", Response: reason, ResolvedBy: optText(by)}); err != nil {
				return err
			}
			return s.notify(ctx, q, "student", cur.StudentClientID, "Re-check answered: "+label, "Your result was changed. "+reason, seatLink(cur.ID))
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		return s.notify(ctx, q, "student", cur.StudentClientID, "Result corrected: "+label, body, seatLink(cur.ID))
	})
	if err != nil {
		return SessionDetail{}, err
	}
	return s.SessionDetail(ctx, sc, sessionID)
}

// Re-checks ------------------------------------------------------------------------

// Appeal is a re-check, as the examiners' list shows it.
type Appeal struct {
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
	StartsAt   time.Time  `json:"starts_at"` // the sitting's
	Result     *Result    `json:"result"`
	Reason     string     `json:"reason"`
	Status     string     `json:"status"` // open | accepted | rejected
	Response   string     `json:"response"`
	ResolvedBy *string    `json:"resolved_by"`
	CreatedAt  time.Time  `json:"created_at"`
	ResolvedAt *time.Time `json:"resolved_at"`
}

// Appeals lists the re-checks of the papers of the admin's branches, open
// first, then the newest.
func (s *Service) Appeals(ctx context.Context, sc scope.Offices) ([]Appeal, error) {
	rows, err := examsdb.New(s.pool).Appeals(ctx, examsdb.AppealsParams{AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return nil, err
	}
	out := make([]Appeal, 0, len(rows))
	for _, r := range rows {
		a := Appeal{ID: r.ID, SeatID: r.SeatID, SessionID: uuidString(r.SessionID), GroupName: r.GroupName,
			Exam: ExamRef{ID: uuidString(r.ExamID), Kind: r.Kind, AcademicYear: r.AcademicYear, Title: r.ExamTitle}, Subject: r.Subject, Retake: r.Retake,
			StartsAt: r.StartsAt.Time.UTC(), Reason: r.Reason, Status: r.Status, Response: r.Response, ResolvedBy: textPtr(r.ResolvedBy),
			CreatedAt: r.CreatedAt.Time.UTC(), ResolvedAt: timePtr(r.ResolvedAt)}
		a.Student.ClientID, a.Student.FirstName, a.Student.LastName = r.StudentClientID, r.FirstName, r.LastName
		if r.SeatStatus == StatusChecked {
			a.Result = resultOf(r.Subject, r.Correct, r.Total)
		}
		out = append(out, a)
	}
	return out, nil
}

// KeepResult answers a re-check: the result stays, and why; the student is told.
func (s *Service) KeepResult(ctx context.Context, sc scope.Offices, by string, id int64, response string) error {
	response = strings.TrimSpace(response)
	if response == "" {
		return &InputError{"write the answer to the student"}
	}
	if len([]rune(response)) > appealMax {
		return &InputError{"the answer is 1000 characters at most"}
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := examsdb.New(tx)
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
		if _, err := s.sessionFor(ctx, q, sc, uuidString(seat.SessionID), true); err != nil {
			return err
		}
		if a.Status != "open" {
			return &StateError{CodeAppealDone, "This re-check is answered already."}
		}
		if err := q.ResolveAppeal(ctx, examsdb.ResolveAppealParams{ID: a.ID, Status: "rejected", Response: response, ResolvedBy: optText(by)}); err != nil {
			return err
		}
		return s.notify(ctx, q, "student", seat.StudentClientID, "Re-check answered: "+what(seat.Kind, seat.Subject, seat.Retake),
			"Your result stays the same. "+response, seatLink(seat.ID))
	})
}

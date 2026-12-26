package ownhomework

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/examtests"
	"github.com/nazacd/makonbook-api/internal/ownhomework/ownhomeworkdb"
	"github.com/nazacd/makonbook-api/internal/platform/alert"
	"github.com/nazacd/makonbook-api/internal/platform/r2"
)

// A reading that can't go on now goes on by itself (spec 46.3). What was
// answered is kept, so a pause costs nothing. The AI being busy ends the
// reading only after two hours without one answer; what only the office can
// solve is told in the alerts chat and the panel, and the reading waits for it.

const (
	waitBusy    = "busy"
	waitStorage = "storage"

	// secondPauses is how often a reading waits for the second model alone:
	// 8 minutes. After that it goes on without it.
	secondPauses = 3

	officeDaysMost = 40 // a reading waits no longer for the office: past the next month's money
)

var (
	// busyPauses come one after another: 1 hour and 53 minutes together.
	busyPauses   = []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute, 20 * time.Minute, 30 * time.Minute, 30 * time.Minute}
	officePauses = []time.Duration{2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 30 * time.Minute} // then the last again

	aiProblems = []string{examtests.OfficeKey, examtests.OfficeMoney, examtests.OfficeModel, examtests.OfficeAccount}
)

// officeTold is what the alerts chat says of each problem.
var officeTold = map[string]string{
	examtests.OfficeKey:     "The AI's provider doesn't accept the server's key. Put a valid key into the server's settings.",
	examtests.OfficeMoney:   "The account at the AI's provider has no money left, or reached its spending limit. Add credit or raise the limit there.",
	examtests.OfficeModel:   "The account at the AI's provider may not use it. Allow it there, or name another one in the server's settings.",
	examtests.OfficeAccount: "The AI's provider refuses every request, even the smallest. Look at the account there: most often it has no credit left.",
	waitStorage:             "The file storage doesn't answer or refuses the server.",
	problemMonth:            "The month's money for reading PDFs is used up. Raise it in the panel, or wait for the next month.",
}

var errStorage = errors.New("the file storage")

// watched is the store, whose errors say that the office has to look at it.
type watched struct{ Store }

func (w watched) told(ctx context.Context, err error) error {
	if err == nil || errors.Is(err, r2.ErrNotFound) || ctx.Err() != nil {
		return err
	}
	return fmt.Errorf("%w: %w: %w", examtests.ErrOffice, errStorage, err)
}

func (w watched) GetUpTo(ctx context.Context, key string, most int64) (r2.Object, error) {
	o, err := w.Store.GetUpTo(ctx, key, most)
	return o, w.told(ctx, err)
}

func (w watched) Put(ctx context.Context, key string, body []byte, contentType string) error {
	return w.told(ctx, w.Store.Put(ctx, key, body, contentType))
}

// waitFor is what a reading waits for after an error; "" when waiting doesn't
// help.
func waitFor(err error) string {
	var known *failure
	var refused *examtests.RequestError
	switch {
	case errors.As(err, &known) && known.code == problemMonth:
		return problemMonth
	case errors.Is(err, errStorage):
		return waitStorage
	case errors.Is(err, examtests.ErrOffice):
		if errors.As(err, &refused) && refused.Office != "" {
			return refused.Office
		}
		return examtests.OfficeAccount
	case errors.Is(err, examtests.ErrNothing) || problemOf(err) != problemStopped:
		return ""
	}
	return waitBusy // the AI, the database, the time of one job: all of them pass
}

// wait puts a reading aside for a while; false when it waited long enough.
func (s *Service) wait(ctx context.Context, job int64, code string, cause error) (bool, error) {
	q := s.q()
	w, err := q.ImportWaits(ctx, job)
	if err != nil {
		return false, err
	}
	if code == waitStorage && w.BusyWaits < 2 && w.Waiting.String != waitStorage {
		code = waitBusy // a moment without it is no reason to call anybody
	}
	var pause time.Duration
	if code == waitBusy {
		if int(w.BusyWaits) >= len(busyPauses) {
			return false, nil
		}
		pause = busyPauses[w.BusyWaits]
		err = q.WaitBusy(ctx, ownhomeworkdb.WaitBusyParams{ID: job, Seconds: int32(pause.Seconds())})
	} else {
		if w.OfficeDays >= officeDaysMost {
			return false, nil
		}
		pause = officePauses[min(int(w.OfficeWaits), len(officePauses)-1)]
		err = q.WaitOffice(ctx, ownhomeworkdb.WaitOfficeParams{ID: job, Waiting: text(code), Seconds: int32(pause.Seconds())})
	}
	if err != nil {
		return false, err
	}
	s.log.Warn("teachers' homework: a reading waits", "import", job, "for", code, "minutes", pause.Minutes(), "err", clip(cause.Error(), 400))
	if code != waitBusy {
		words, model := "", ""
		var refused *examtests.RequestError
		if errors.As(cause, &refused) {
			if words = refused.Message; code == examtests.OfficeModel {
				model = refused.Model
			}
		} else if code == waitStorage {
			words = clip(cause.Error(), 200)
		}
		s.officeProblem(ctx, code, model, words)
	}
	return true, nil
}

// WithAlerts tells the office's chat what only it can solve (the worker).
func (s *Service) WithAlerts(n alert.Notifier, panel string) *Service {
	s.alerts, s.panel = n, panel
	return s
}

// officeProblem notes what only the office can solve, and tells the chat once.
// The reading waits for it, but for one model while another does the work.
func (s *Service) officeProblem(ctx context.Context, code, model, words string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	q := s.q()
	if err := q.OfficeProblem(ctx, ownhomeworkdb.OfficeProblemParams{Code: code, Model: model, Message: words}); err != nil {
		s.log.Error("teachers' homework: an office problem not noted", "code", code, "err", err)
		return
	}
	if n, err := q.ToTellOffice(ctx, ownhomeworkdb.ToTellOfficeParams{Code: code, Model: model}); err != nil || n == 0 || s.alerts == nil {
		return
	}
	msg, after := "Homework from PDFs: the reading waits. "+officeTold[code], "the reading goes on by itself afterwards."
	if code == examtests.OfficeModel {
		msg, after = "Homework from PDFs: the model "+model+" can't be used. "+officeTold[code], "the reading goes on with the other model, or by itself afterwards."
	}
	if words != "" {
		msg += "\nWhat the answer says: " + words
	}
	msg += "\nTeachers don't have to do anything: " + after
	if s.panel != "" {
		msg += "\n" + s.panel + "/homework/imports"
	}
	if err := s.alerts.Notify(ctx, msg); err != nil {
		s.log.Error("teachers' homework: the alerts chat wasn't told", "code", code, "err", err)
		_ = q.OfficeNotTold(ctx, ownhomeworkdb.OfficeNotToldParams{Code: code, Model: model})
	}
}

// answers notes that the AI answers, once in a run: nothing waits for it. And
// which model does: the account may use that one.
func (a *allowed) answers(ctx context.Context, model string) {
	ctx = context.WithoutCancel(ctx)
	q := a.s.q()
	note := func(err error) {
		if err != nil {
			a.s.log.Error("teachers' homework: an answer not noted", "err", err)
		}
	}
	a.answered.Do(func() {
		note(q.ImportAnswered(ctx, a.job))
		note(q.OfficeOver(ctx, []string{problemMonth, examtests.OfficeKey, examtests.OfficeMoney, examtests.OfficeAccount}))
		note(q.WakeImports(ctx, append([]string{waitBusy}, aiProblems...)))
	})
	if _, before := a.models.LoadOrStore(model, true); !before {
		note(q.ModelAllowed(ctx, model))
	}
}

// failed keeps a request that failed: what the office needs to see the cause,
// never what the page says.
// passed: the reading goes on without it.
func (a *allowed) failed(ctx context.Context, step string, err error, passed bool) {
	p := ownhomeworkdb.AddFailureParams{ImportID: a.job, Step: step, Kind: "error"}
	if n := examtests.PageAsked(ctx); n > 0 {
		p.Page = pgtype.Int4{Int32: int32(n), Valid: true} //nolint:gosec // small
	}
	var r *examtests.RequestError
	switch {
	case errors.As(err, &r):
		p.Model, p.Kind, p.RequestID, p.Message, p.TokensOut = r.Model, r.Type, r.RequestID, r.Message, r.TokensOut
		if r.Status > 0 {
			p.Status = pgtype.Int4{Int32: int32(r.Status), Valid: true} //nolint:gosec // small
		}
	case errors.Is(err, errEnough):
		if a.enough.Swap(true) {
			return // told once
		}
		p.Kind = "ceiling"
	}
	ctx = context.WithoutCancel(ctx)
	a.s.log.Warn("teachers' homework: a request failed", "import", a.job, "step", step, "page", p.Page.Int32, "model", p.Model, "status", p.Status.Int32,
		"kind", p.Kind, "request_id", p.RequestID, "tokens_out", p.TokensOut, "message", p.Message)
	if err := a.s.q().AddFailure(ctx, p); err != nil {
		a.s.log.Error("teachers' homework: a failed request not noted", "err", err)
	}
	if passed && r != nil && r.Office != "" {
		a.s.officeProblem(ctx, r.Office, r.Model, r.Message) // told all the same; a reading that waits tells it itself
	}
}

// panel: what the office sees ---------------------------------------------------------

// OfficeProblem is what the reading of PDFs needs the office for.
type OfficeProblem struct {
	Code    string    `json:"code"`  // ai_key | ai_money | ai_model | ai_account | storage | month_limit
	Model   string    `json:"model"` // ai_model's
	Message string    `json:"message"`
	Since   time.Time `json:"since"`
}

// PanelImport is one of the latest readings.
type PanelImport struct {
	ID         int64      `json:"id"`
	Teacher    string     `json:"teacher"`
	State      string     `json:"state"` // queued | reading | waiting | read | failed | deleted
	Step       string     `json:"step"`
	Waiting    *string    `json:"waiting"` // busy, or an office problem's code
	NextTryAt  *time.Time `json:"next_try_at"`
	Problem    *string    `json:"problem"` // of one that wasn't read
	Error      *string    `json:"error"`
	Pages      int        `json:"pages"`
	Questions  int        `json:"questions"`
	Dollars    float64    `json:"dollars"`
	CreatedAt  time.Time  `json:"created_at"`
	FinishedAt *time.Time `json:"finished_at"`
	Failures   int        `json:"failures"` // how many of its requests failed
}

// FailedRequest is a request of a reading that failed.
type FailedRequest struct {
	ID        int64     `json:"id"`
	At        time.Time `json:"at"`
	Step      string    `json:"step"` // outline | read | count | key | pictures | solve | again
	Page      *int      `json:"page"`
	Model     string    `json:"model"`
	Status    *int      `json:"status"` // null: no answer came
	Kind      string    `json:"kind"`
	RequestID string    `json:"request_id"`
	Message   string    `json:"message"`
	TokensOut int64     `json:"tokens_out"`
}

const panelPage = 30 // imports, and failed requests, in one list

// OfficeProblems lists what the office has to solve now.
func (s *Service) OfficeProblems(ctx context.Context) ([]OfficeProblem, error) {
	rows, err := s.q().OfficeProblems(ctx)
	out := make([]OfficeProblem, 0, len(rows))
	for _, p := range rows {
		out = append(out, OfficeProblem{Code: p.Code, Model: p.Model, Message: p.Message, Since: p.Since.Time.UTC()})
	}
	return out, err
}

// Imports lists the latest readings, those before one when before isn't 0;
// more: there are others.
func (s *Service) Imports(ctx context.Context, before int64) (out []PanelImport, more bool, err error) {
	rows, err := s.q().PanelImports(ctx, ownhomeworkdb.PanelImportsParams{Before: before, Most: panelPage + 1})
	if err != nil {
		return nil, false, err
	}
	if more = len(rows) > panelPage; more {
		rows = rows[:panelPage]
	}
	out = make([]PanelImport, len(rows))
	for i, r := range rows {
		x := PanelImport{ID: r.ID, Teacher: strings.TrimSpace(r.FirstName + " " + r.LastName), State: "reading", Step: r.Step, Pages: int(r.Pages), Questions: int(r.Questions),
			Dollars: dollars(r.CostMicro), CreatedAt: r.CreatedAt.Time.UTC(), FinishedAt: timePtr(r.FinishedAt), Error: textPtr(r.Error), Failures: int(r.Failures)}
		switch {
		case r.Gone:
			x.State = "deleted"
		case r.FinishedAt.Valid && r.Error.Valid:
			x.State, x.Problem = "failed", textPtr(r.Problem)
		case r.FinishedAt.Valid:
			x.State = "read"
		case r.WaitUntil.Valid:
			x.State, x.Waiting, x.NextTryAt = "waiting", textPtr(r.Waiting), timePtr(r.WaitUntil)
		case r.Step == "queued" && r.Attempts == 0:
			x.State = "queued"
		}
		out[i] = x
	}
	return out, more, nil
}

// Failures lists a reading's failed requests, the latest first, those before
// one when before isn't 0.
func (s *Service) Failures(ctx context.Context, job, before int64) (out []FailedRequest, more bool, err error) {
	q := s.q()
	there, err := q.ImportExists(ctx, job)
	if err != nil {
		return nil, false, err
	}
	if !there {
		return nil, false, ErrNotFound
	}
	rows, err := q.PanelFailures(ctx, ownhomeworkdb.PanelFailuresParams{ImportID: job, Before: before, Most: panelPage + 1})
	if err != nil {
		return nil, false, err
	}
	if more = len(rows) > panelPage; more {
		rows = rows[:panelPage]
	}
	out = make([]FailedRequest, 0, len(rows))
	for _, f := range rows {
		out = append(out, FailedRequest{ID: f.ID, At: f.At.Time.UTC(), Step: f.Step, Page: intPtr(f.Page), Model: f.Model, Status: intPtr(f.Status), Kind: f.Kind,
			RequestID: f.RequestID, Message: f.Message, TokensOut: f.TokensOut})
	}
	return out, more, nil
}

func intPtr(n pgtype.Int4) *int {
	if !n.Valid {
		return nil
	}
	v := int(n.Int32)
	return &v
}

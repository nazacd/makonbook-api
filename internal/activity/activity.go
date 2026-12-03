// Package activity counts the days people used the platform (spec 31): one
// row per person and school day, written the first time they are seen that
// day. Who and when only: no address, no device, nothing they did. It starts
// counting when it is deployed and never claims earlier days.
package activity

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/activity/activitydb"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
)

// Kinds of people counted.
const (
	Student = "student"
	Teacher = "teacher"
	Parent  = "parent" // by the child's client id: a family counts once
)

type Recorder struct {
	pool *pgxpool.Pool
	loc  *time.Location
	now  func() time.Time

	mu   sync.Mutex
	day  string          // the school day the set below is of
	seen map[string]bool // kind:id written today
}

func NewRecorder(pool *pgxpool.Pool, loc *time.Location) *Recorder {
	return &Recorder{pool: pool, loc: loc, now: time.Now, seen: map[string]bool{}}
}

// Seen notes that a person used the platform now. The first time in a school
// day it writes a row; after that it costs a map lookup. It never fails the
// request: a miss is logged and forgotten.
func (r *Recorder) Seen(ctx context.Context, kind string, id int32) {
	if r == nil {
		return
	}
	local := r.now().In(r.loc)
	day := local.Format(time.DateOnly)
	k := kind + ":" + itoa(id)
	r.mu.Lock()
	if r.day != day {
		r.day, r.seen = day, map[string]bool{}
	}
	done := r.seen[k]
	r.seen[k] = true
	r.mu.Unlock()
	if done {
		return
	}
	date := pgtype.Date{Time: time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC), Valid: true}
	if err := activitydb.New(r.pool).MarkActive(ctx, activitydb.MarkActiveParams{PersonKind: kind, PersonID: id, Day: date}); err != nil && ctx.Err() == nil {
		slog.WarnContext(ctx, "activity: not recorded", "error", err)
		r.mu.Lock()
		delete(r.seen, k) // try again on their next request
		r.mu.Unlock()
	}
}

func itoa(n int32) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [12]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// Report is GET /v1/admin/reports/activity: how many different people used
// the platform today, in the last 15 and 30 days and in the month before
// this one, and each of the last 30 days by kind.
type Report struct {
	Today         int    `json:"today"`
	Last15        int    `json:"last_15"`
	Last30        int    `json:"last_30"`
	PreviousMonth string `json:"previous_month"` // "2026-11"
	PreviousCount int    `json:"previous_count"`
	Days          []Day  `json:"days"`
}

type Day struct {
	Date     string `json:"date"`
	Students int    `json:"students"`
	Teachers int    `json:"teachers"`
	Parents  int    `json:"parents"`
	Total    int    `json:"total"`
}

// Report reads the figures as of now.
func (r *Recorder) Report(ctx context.Context) (Report, error) {
	local := r.now().In(r.loc)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	d := func(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }
	q := activitydb.New(r.pool)
	count := func(since, until time.Time) (int, error) {
		n, err := q.Distinct(ctx, activitydb.DistinctParams{Since: d(since), Until: d(until)})
		return int(n), err
	}
	var out Report
	var err error
	if out.Today, err = count(today, today); err != nil {
		return Report{}, err
	}
	if out.Last15, err = count(today.AddDate(0, 0, -14), today); err != nil {
		return Report{}, err
	}
	if out.Last30, err = count(today.AddDate(0, 0, -29), today); err != nil {
		return Report{}, err
	}
	thisMonth := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC)
	prev := thisMonth.AddDate(0, -1, 0)
	out.PreviousMonth = prev.Format("2006-01")
	if out.PreviousCount, err = count(prev, thisMonth.AddDate(0, 0, -1)); err != nil {
		return Report{}, err
	}
	rows, err := q.ByDay(ctx, activitydb.ByDayParams{Since: d(today.AddDate(0, 0, -29)), Until: d(today)})
	if err != nil {
		return Report{}, err
	}
	byDay := map[string]*Day{}
	for _, row := range rows {
		k := row.Day.Time.Format(time.DateOnly)
		day := byDay[k]
		if day == nil {
			day = &Day{Date: k}
			byDay[k] = day
		}
		switch row.PersonKind {
		case Student:
			day.Students = int(row.People)
		case Teacher:
			day.Teachers = int(row.People)
		case Parent:
			day.Parents = int(row.People)
		}
		day.Total += int(row.People)
	}
	out.Days = make([]Day, 0, 30)
	for i := 0; i < 30; i++ {
		k := today.AddDate(0, 0, -i).Format(time.DateOnly)
		if day := byDay[k]; day != nil {
			out.Days = append(out.Days, *day)
		} else {
			out.Days = append(out.Days, Day{Date: k})
		}
	}
	return out, nil
}

// RegisterAdmin adds the admins' report; require is the admin panel's Require.
func (r *Recorder) RegisterAdmin(mux *http.ServeMux, require func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /v1/admin/reports/activity", require(func(w http.ResponseWriter, req *http.Request) {
		out, err := r.Report(req.Context())
		if err != nil {
			slog.ErrorContext(req.Context(), "activity report", "error", err)
			httpx.WriteError(w, req, http.StatusInternalServerError, httpx.CodeInternal, "something went wrong")
			return
		}
		httpx.WriteJSON(w, req, http.StatusOK, out)
	}))
}

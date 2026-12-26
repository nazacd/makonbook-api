package placement

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/platform/ratelimit"
)

type guard = func(http.HandlerFunc) http.HandlerFunc
type handler struct{ db *pgxpool.Pool }

func Register(mux *http.ServeMux, db *pgxpool.Pool, student, admin guard, proxy bool) {
	h := handler{db}
	limiter := ratelimit.New(120, time.Minute)
	public := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			if !limiter.Allow(httpx.ClientIP(r, proxy), time.Now()) {
				httpx.WriteError(w, r, 429, httpx.CodeRateLimited, "Please wait a minute.")
				return
			}
			next(w, r)
		}
	}
	onlyStudent := func(next http.HandlerFunc) http.HandlerFunc {
		return student(func(w http.ResponseWriter, r *http.Request) {
			p, _ := auth.PrincipalFrom(r.Context())
			if p.Kind != people.KindStudent {
				httpx.WriteError(w, r, 403, httpx.CodeForbidden, "Student account required.")
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			next(w, r)
		})
	}
	mux.HandleFunc("POST /v1/placement/start", public(h.start))
	mux.HandleFunc("POST /v1/placement/finish", public(h.finish))
	mux.HandleFunc("POST /v1/me/placement/claim", onlyStudent(h.claim))
	mux.HandleFunc("GET /v1/me/placement", onlyStudent(h.history))
	mux.HandleFunc("GET /v1/admin/placement", admin(h.leads))
}
func fail(w http.ResponseWriter, r *http.Request) {
	httpx.WriteError(w, r, 500, httpx.CodeInternal, "Could not save or load the level check.")
}
func hash(ticket string) []byte { b := sha256.Sum256([]byte(ticket)); return b[:] }

type contact struct {
	First string `json:"first"`
	Last  string `json:"last"`
	Phone string `json:"phone"`
}

func (h handler) start(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Subject string `json:"subject"`
		QR      bool   `json:"qr"`
		contact
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	qs := bank(in.Subject)
	in.First = strings.TrimSpace(in.First)
	in.Last = strings.TrimSpace(in.Last)
	phone, ok := people.NormalizePhone(in.Phone)
	if len(qs) == 0 || (!in.QR && (!ok || len(in.First) == 0 || len(in.Last) == 0 || len(in.First) > 180 || len(in.Last) > 180)) {
		httpx.WriteError(w, r, 422, httpx.CodeBadRequest, "Check your name, surname, subject and phone number.")
		return
	}
	if in.QR {
		in.First = ""
		in.Last = ""
		phone = ""
	}
	key := make([]byte, 32)
	rand.Read(key)
	ticket := hex.EncodeToString(key)
	_, err := h.db.Exec(r.Context(), `INSERT INTO placement_attempts(ticket_hash,subject,first_name,last_name,phone)
 VALUES($1,$2,nullif($3,''),nullif($4,''),nullif($5,''))`, hash(ticket), in.Subject, in.First, in.Last, phone)
	if err != nil {
		fail(w, r)
		return
	}
	for i := range qs {
		qs[i].Correct = nil
		qs[i].Explanation = ""
	}
	httpx.WriteJSON(w, r, 201, map[string]any{"ticket": ticket, "questions": qs})
}

type result struct {
	Subject  string    `json:"subject"`
	Score    int       `json:"score"`
	Level    string    `json:"level"`
	Finished time.Time `json:"finished"`
}

func (h handler) finish(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Ticket  string         `json:"ticket"`
		Answers map[int]string `json:"answers"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	var subject string
	err := h.db.QueryRow(r.Context(), "SELECT subject FROM placement_attempts WHERE ticket_hash=$1", hash(in.Ticket)).Scan(&subject)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(w, r)
		return
	}
	if err != nil {
		fail(w, r)
		return
	}
	qs := bank(subject)
	for id, value := range in.Answers {
		if id < 1 || id > len(qs) || len(value) > 64 {
			httpx.WriteError(w, r, 422, httpx.CodeBadRequest, "Invalid answers.")
			return
		}
	}
	score, level := grade(qs, in.Answers)
	var out result
	// Retries after a network failure return the original result, never regrade it.
	err = h.db.QueryRow(r.Context(), `UPDATE placement_attempts SET score=coalesce(score,$2),level=coalesce(level,$3),
 answers=coalesce(answers,$4::jsonb),finished_at=coalesce(finished_at,now())
 WHERE ticket_hash=$1 RETURNING subject,score,level,finished_at`, hash(in.Ticket), score, level, in.Answers).Scan(&out.Subject, &out.Score, &out.Level, &out.Finished)
	if err != nil {
		fail(w, r)
		return
	}
	httpx.WriteJSON(w, r, 200, out)
}
func (h handler) claim(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Ticket string `json:"ticket"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	cmd, err := h.db.Exec(r.Context(), `UPDATE placement_attempts SET student=$2 WHERE ticket_hash=$1 AND finished_at IS NOT NULL AND (student IS NULL OR student=$2)`, hash(in.Ticket), p.ID)
	if err != nil {
		fail(w, r)
		return
	}
	if cmd.RowsAffected() == 0 {
		httpx.NotFound(w, r)
		return
	}
	httpx.WriteJSON(w, r, 200, map[string]bool{"saved": true})
}

type review struct {
	result
	ID      int64          `json:"id"`
	Answers map[int]string `json:"answers"`
	Missed  []question     `json:"missed"`
}

func (h handler) history(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	rows, err := h.db.Query(r.Context(), `SELECT id,subject,score,level,finished_at,answers FROM placement_attempts WHERE student=$1 ORDER BY finished_at DESC,id DESC LIMIT 20`, p.ID)
	if err != nil {
		fail(w, r)
		return
	}
	defer rows.Close()
	out := []review{}
	for rows.Next() {
		x := review{Missed: []question{}}
		if err = rows.Scan(&x.ID, &x.Subject, &x.Score, &x.Level, &x.Finished, &x.Answers); err != nil {
			fail(w, r)
			return
		}
		for _, q := range bank(x.Subject) {
			if !q.right(x.Answers[q.ID]) {
				x.Missed = append(x.Missed, q)
			}
		}
		out = append(out, x)
	}
	if rows.Err() != nil {
		fail(w, r)
		return
	}
	httpx.WriteJSON(w, r, 200, out)
}

func (h handler) leads(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	rows, err := h.db.Query(r.Context(), `SELECT id,first_name,last_name,phone,subject,started_at,score,level FROM placement_attempts WHERE phone IS NOT NULL AND ($1::bigint=0 OR id<$1) ORDER BY id DESC LIMIT 50`, before)
	if err != nil {
		fail(w, r)
		return
	}
	defer rows.Close()
	type lead struct {
		contact
		ID      int64     `json:"id"`
		Subject string    `json:"subject"`
		Started time.Time `json:"started"`
		Score   *int      `json:"score"`
		Level   *string   `json:"level"`
	}
	out := []lead{}
	for rows.Next() {
		var x lead
		if err = rows.Scan(&x.ID, &x.First, &x.Last, &x.Phone, &x.Subject, &x.Started, &x.Score, &x.Level); err != nil {
			fail(w, r)
			return
		}
		out = append(out, x)
	}
	if rows.Err() != nil {
		fail(w, r)
		return
	}
	httpx.WriteJSON(w, r, 200, out)
}

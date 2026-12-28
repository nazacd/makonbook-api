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
	mux.HandleFunc("POST /v1/placement/lock", public(h.submit(true)))
	mux.HandleFunc("POST /v1/placement/finish", public(h.submit(false)))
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
		Online  bool   `json:"online"`
		QR      bool   `json:"qr"`
		contact
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	version := "school1"
	if in.Online {
		version = "online1"
	}
	qs := loadBank(in.Subject, version)
	in.First = strings.TrimSpace(in.First)
	in.Last = strings.TrimSpace(in.Last)
	phone, ok := people.NormalizePhone(in.Phone)
	if len(qs) == 0 || (in.QR && in.Online) || (!in.QR && (!ok || len(in.First) == 0 || len(in.Last) == 0 || len(in.First) > 180 || len(in.Last) > 180)) {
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
	var started time.Time
	err := h.db.QueryRow(r.Context(), `INSERT INTO placement_attempts(ticket_hash,subject,first_name,last_name,phone,bank_version)
 VALUES($1,$2,nullif($3,''),nullif($4,''),nullif($5,''),$6) RETURNING started_at`, hash(ticket), in.Subject, in.First, in.Last, phone, version).Scan(&started)
	if err != nil {
		fail(w, r)
		return
	}
	out := section(version, in.Subject, false, started)
	out["ticket"] = ticket
	httpx.WriteJSON(w, r, 201, out)
}

type result struct {
	Subject   string     `json:"subject"`
	Online    bool       `json:"online"`
	Score     *int       `json:"score"`
	Level     string     `json:"level"`
	Finished  time.Time  `json:"finished"`
	Breakdown *breakdown `json:"breakdown"`
}

func (h handler) submit(lock bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Ticket  string         `json:"ticket"`
			Answers map[int]string `json:"answers"`
		}
		if !httpx.DecodeJSON(w, r, &in) {
			return
		}
		ctx := r.Context()
		tx, err := h.db.Begin(ctx)
		if err != nil {
			fail(w, r)
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()
		var version, subject string
		var first map[int]string
		var started time.Time
		var finished *time.Time
		var out result
		err = tx.QueryRow(ctx, `SELECT bank_version,subject,locked_answers,started_at,finished_at,score,coalesce(level,''),breakdown FROM placement_attempts WHERE ticket_hash=$1 FOR UPDATE`, hash(in.Ticket)).Scan(&version, &subject, &first, &started, &finished, &out.Score, &out.Level, &out.Breakdown)
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.NotFound(w, r)
			return
		}
		if err != nil {
			fail(w, r)
			return
		}
		out.Subject = subject
		out.Online = version == "online1"
		if finished != nil {
			if lock {
				httpx.WriteError(w, r, 409, httpx.CodeBadRequest, "Test already submitted.")
				return
			}
			out.Finished = *finished
			httpx.WriteJSON(w, r, 200, out)
			return
		}
		if lock && (subject != "math" || version == "legacy") {
			httpx.WriteError(w, r, 422, httpx.CodeBadRequest, "No calculator section.")
			return
		}
		if in.Answers == nil {
			in.Answers = map[int]string{}
		}
		size := len(loadBank(subject, version))
		for id, value := range in.Answers {
			if id < 1 || id > size || len(value) > 64 || calculator(version, subject, id) != (!lock && first != nil) {
				httpx.WriteError(w, r, 422, httpx.CodeBadRequest, "Invalid answers for this section.")
				return
			}
		}
		if lock {
			// Retrying a lost response only reopens part two, never replaces part one.
			if first == nil {
				_, err = tx.Exec(ctx, `UPDATE placement_attempts SET locked_answers=$2 WHERE ticket_hash=$1`, hash(in.Ticket), in.Answers)
			}
			if err != nil || tx.Commit(ctx) != nil {
				fail(w, r)
				return
			}
			httpx.WriteJSON(w, r, 200, section(version, subject, true, started))
			return
		}
		for id, v := range first {
			in.Answers[id] = v
		}
		score, level, stats := evaluate(version, subject, in.Answers)
		err = tx.QueryRow(ctx, `UPDATE placement_attempts SET answers=$2,score=$3,level=$4,breakdown=$5,finished_at=now()
 WHERE ticket_hash=$1 RETURNING finished_at`, hash(in.Ticket), in.Answers, score, level, stats).Scan(&out.Finished)
		if err != nil || tx.Commit(ctx) != nil {
			fail(w, r)
			return
		}
		out.Score = score
		out.Level = level
		out.Breakdown = &stats
		httpx.WriteJSON(w, r, 200, out)
	}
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
	rows, err := h.db.Query(r.Context(), `SELECT id,subject,score,level,finished_at,answers,bank_version,breakdown FROM placement_attempts WHERE student=$1 ORDER BY finished_at DESC,id DESC LIMIT 20`, p.ID)
	if err != nil {
		fail(w, r)
		return
	}
	defer rows.Close()
	out := []review{}
	for rows.Next() {
		var version string
		x := review{Missed: []question{}}
		if err = rows.Scan(&x.ID, &x.Subject, &x.Score, &x.Level, &x.Finished, &x.Answers, &version, &x.Breakdown); err != nil {
			fail(w, r)
			return
		}
		x.Online = version == "online1"
		for _, q := range loadBank(x.Subject, version) {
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
	rows, err := h.db.Query(r.Context(), `SELECT id,first_name,last_name,phone,subject,started_at,score,level,bank_version='online1',breakdown FROM placement_attempts WHERE phone IS NOT NULL AND ($2='' OR $2=CASE WHEN bank_version='online1' THEN 'online' ELSE 'offline' END) AND ($1::bigint=0 OR id<$1) ORDER BY id DESC LIMIT 50`, before, r.URL.Query().Get("department"))
	if err != nil {
		fail(w, r)
		return
	}
	defer rows.Close()
	type lead struct {
		Online    bool       `json:"online"`
		Breakdown *breakdown `json:"breakdown"`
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
		if err = rows.Scan(&x.ID, &x.First, &x.Last, &x.Phone, &x.Subject, &x.Started, &x.Score, &x.Level, &x.Online, &x.Breakdown); err != nil {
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

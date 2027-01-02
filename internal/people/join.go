package people

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Joining an account the office made in the panel (teachers.source 'office',
// spec 36.6) to the HolliHop card of the same person: everything that names
// the account's id is moved to the card's, and the account's row goes. The
// sync does it by itself when the phone and the name are the same, and the
// office for the rest.
//
// What names a teacher is in many features' tables, with and without a
// foreign key, so it is written down here in one list (teacherRefs, and
// teacherRefsByHand for what needs more than an UPDATE). A test reads the
// database's catalog and fails on a column that is in neither, so a new one
// can't be forgotten. The statements are built from that list, not by sqlc.

// ErrNotJoinable: the account or the card isn't (any longer) one that can be
// joined.
var ErrNotJoinable = errors.New("these two can't be joined")

// SyncName is who the sync's own changes are by, in the support log.
const SyncName = "HolliHop sync"

// Join is an office account that became a HolliHop teacher's.
type Join struct {
	AccountID int32 `json:"account_id"`
	TeacherID int32 `json:"teacher_id"`
	// Dropped names what both had and only one can: "password", "username",
	// "email", "telegram", "photo", "support_profile".
	Dropped []string `json:"dropped,omitempty"`
	// Overlaps counts the pairs of planned support lessons at one hour, one
	// of each: both are kept, and the teacher is told.
	Overlaps int `json:"overlaps,omitempty"`
}

// teacherRef is a column that holds a teacher's id.
type teacherRef struct {
	Table, Column string
	// Where: the rows whose id is a teacher's ("" when all are); the table is x.
	Where string
	// Unique: a teacher has one row for each of these. Where both have one,
	// the card's stays, or the account's when AccountWins.
	Unique      []string
	AccountWins bool
	Array       bool // an array of ids
}

const aTeacher = "x.person_kind = 'teacher'"

// teacherRefs are the columns moved with an UPDATE. An office account can't
// be in some of them (it teaches no group): they are moved all the same, and
// a row that can't move (both have one where only one can be, and nothing
// here says which) stops the join rather than losing it.
var teacherRefs = []teacherRef{
	// How they sign in (credentials and telegram_links by hand). The phones
	// they get pushes on hang on the sessions.
	{Table: "auth_sessions", Column: "person_id", Where: aTeacher},
	{Table: "auth_tickets", Column: "person_id", Where: aTeacher},
	{Table: "oauth_states", Column: "person_id", Where: aTeacher},
	{Table: "email_codes", Column: "person_id", Where: aTeacher},
	{Table: "google_links", Column: "person_id", Where: aTeacher},
	{Table: "apple_links", Column: "person_id", Where: aTeacher},
	{Table: "push_prefs", Column: "person_id", Where: aTeacher, Unique: []string{"device_id"}, AccountWins: true},
	{Table: "notifications", Column: "person_id", Where: aTeacher},
	{Table: "activity_days", Column: "person_id", Where: aTeacher, Unique: []string{"day"}},
	{Table: "library_progress", Column: "person_id", Where: aTeacher, Unique: []string{"book_id"}}, // the further page first
	{Table: "moderation_checks", Column: "person_id", Where: aTeacher},

	// Support (the role itself, its requests, clashes and attachments by hand).
	{Table: "support_sessions", Column: "teacher_id"},
	{Table: "support_bookings", Column: "teacher_id"},
	{Table: "support_log", Column: "teacher_id"},
	{Table: "support_teachers", Column: "vouched_id", Where: "x.vouched_type = 'Teacher'"},
	{Table: "homework_checks", Column: "support_teacher_id"},
	{Table: "homework_checks", Column: "teacher_ids", Array: true},
	{Table: "homework_marks", Column: "marked_by"},

	// Their own homework and its reminders (spec 46).
	{Table: "homework_sets", Column: "teacher_id"},
	{Table: "homework_imports", Column: "teacher_id"},
	{Table: "homework_uploads", Column: "teacher_id", Unique: []string{"key"}},
	{Table: "homework_gives", Column: "teacher_id", Unique: []string{"key", "group_id"}},
	{Table: "homework_lesson_answers", Column: "teacher_id"},
	{Table: "homework_told", Column: "teacher_id", Unique: []string{"group_id", "day", "again"}},

	// Their own practice (spec 9.7). One unfinished set each: the card's stays.
	{Table: "practice_attempts", Column: "teacher_id"},
	{Table: "roadmap_assessments", Column: "teacher_id", Where: "x.finished_at IS NULL", Unique: []string{"kind"}},
	{Table: "roadmap_assessments", Column: "teacher_id"},
	{Table: "question_answers", Column: "teacher_id"},
	{Table: "saved_questions", Column: "teacher_id", Unique: []string{"question_id"}},

	// Teaching.
	{Table: "assignments", Column: "teacher_id"},
	{Table: "attendance_sessions", Column: "teacher_id"},
	{Table: "attendance_audit", Column: "actor_id", Where: "(x.actor_kind = 'teacher' OR (x.actor_kind = 'admin' AND x.actor_member_type = 'Teacher'))"},
	{Table: "exam_sessions", Column: "teacher_id"},
	{Table: "foundation_due_dates", Column: "teacher_id"},
	{Table: "foundation_extra_stops", Column: "teacher_id"},
	{Table: "foundation_flow_actions", Column: "teacher_id"},
	{Table: "foundation_group_position", Column: "set_by_teacher"},
	{Table: "lesson_ratings", Column: "teacher_id"},
	{Table: "rating_obligations", Column: "teacher_ids", Array: true},
	{Table: "week_ratings", Column: "teacher_id"},
	{Table: "week_obligations", Column: "teacher_ids", Array: true},
	{Table: "week_lesson_teachers", Column: "teacher_ids", Array: true},
	{Table: "week_rating_saves", Column: "teacher_id"},
	{Table: "rating_reminders", Column: "teacher_id", Unique: []string{"date"}},
	{Table: "schedule_items", Column: "teacher_ids", Array: true},
	{Table: "vocab_user_decks", Column: "hidden_by"},

	// SAT results.
	{Table: "sat_credits", Column: "teacher_id"},
	{Table: "sat_credit_shares", Column: "teacher_id"},
	{Table: "sat_senders", Column: "teacher_id"},
	{Table: "sat_teacher_merges", Column: "teacher_id"},
	{Table: "sat_teacher_merges", Column: "into_id"},
	{Table: "teacher_portraits", Column: "teacher_id"},

	// The school's employees (spec 44).
	{Table: "staff", Column: "teacher_id"},

	// The panel's history (the access itself by hand).
	{Table: "admin_access_changes", Column: "member_id", Where: "x.member_type = 'Teacher'"},
	{Table: "admin_access_changes", Column: "by_id", Where: "x.by_type = 'Teacher'"},
}

// teacherRefsByHand are the columns JoinTeacher moves with more than an
// UPDATE, and where.
var teacherRefsByHand = map[string]string{
	"credentials.person_id":                  "joinSignIn",
	"telegram_links.person_id":               "joinSignIn",
	"support_teachers.teacher_id":            "joinSupport",
	"support_hours.teacher_id":               "joinSupport",
	"support_requests.teacher_id":            "joinSupport",
	"support_attachments.teacher_id":         "joinSupport",
	"support_attachments.support_teacher_id": "joinSupport",
	"support_clashes.support_teacher_id":     "joinSupport",
	"support_clashes.teacher_a":              "joinSupport",
	"support_clashes.teacher_b":              "joinSupport",
	"admin_access.member_id":                 "joinRest",
	"admin_sessions.member_id":               "joinRest",
	"arena_players.person_id":                "joinRest",
	"data_quality_issues.person_id":          "joinRest",
	"person_permissions.person_id":           "the join's line in the support log moves them (00098)",
	"moderation_waiting.person_id":           "the join's line in the support log moves them (00098)",
	"support_joins.account_id":               "goes with the account: the support log has the join",
	"support_joins.person_id":                "HolliHop's person, never an office account",
}

// joinSide is one of the two teachers, as they are before the join.
type joinSide struct {
	id        int32
	source    string
	active    bool
	activated time.Time
}

// overlap is a support lesson of the account's and one of the card's, both
// planned, at one hour.
type overlap struct {
	StartsAt time.Time `json:"starts_at"` // the later start
	Topics   []string  `json:"topics"`
}

// joiner runs one join's statements, remembering the first error.
type joiner struct {
	ctx     context.Context
	tx      pgx.Tx
	from    joinSide // the office's account
	to      joinSide // HolliHop's card
	dropped []string
	lost    map[string]any // what the dropped support profile said
	overlap []overlap      // planned lessons at one hour
	served  bool           // one was the other's support teacher
	err     error
}

// exec runs one statement: @account is the account's id, @card the card's.
func (j *joiner) exec(what, sql string, more ...pgx.NamedArgs) {
	if j.err != nil {
		return
	}
	args := pgx.NamedArgs{"account": j.from.id, "card": j.to.id}
	for _, m := range more {
		maps.Copy(args, m)
	}
	if _, err := j.tx.Exec(j.ctx, sql, args); err != nil {
		j.err = fmt.Errorf("%s: %w", what, err)
	}
}

func (j *joiner) scan(what, sql string, dest ...any) {
	if j.err != nil {
		return
	}
	if err := j.tx.QueryRow(j.ctx, sql, pgx.NamedArgs{"account": j.from.id, "card": j.to.id}).Scan(dest...); err != nil {
		j.err = fmt.Errorf("%s: %w", what, err)
	}
}

// JoinTeacher makes the office account from the HolliHop teacher to, inside
// the caller's transaction (which holds LockPhones): their password,
// sessions, linked accounts, notifications, attached teachers, checks, marks,
// support hours, sessions, requests, ratings and panel access all become the
// card's, and the account's row goes. The names, the phone and the status are
// HolliHop's from then on.
//
// Where both have what only one can be, the account wins, because it is the
// one the person signs in to with that number today (their password,
// username, email, Telegram, photo and support profile); a switched-off
// account loses, and its old password never works again. The other's
// sessions, Google and Apple accounts and everything done with either stay.
//
// The account's row is locked first. What is written for a teacher holds that
// row (HoldTeacher; signing in, books and push settings: the triggers of
// 00095; the rest: its foreign key), so it is written before and moved here,
// or it waits and is written for the card, or it is refused; it isn't answered
// as saved and then lost.
func JoinTeacher(ctx context.Context, tx pgx.Tx, from, to int32, by string) (Join, error) {
	j := &joiner{ctx: ctx, tx: tx}
	rows, err := tx.Query(ctx, `SELECT id, source, deactivated_at IS NULL AND NOT fired, activated_at FROM teachers
		WHERE id IN ($1, $2) ORDER BY id FOR UPDATE`, from, to)
	if err != nil {
		return Join{}, fmt.Errorf("join %d to %d: %w", from, to, err)
	}
	sides, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (s joinSide, err error) {
		err = r.Scan(&s.id, &s.source, &s.active, &s.activated)
		return s, err
	})
	if err != nil {
		return Join{}, fmt.Errorf("join %d to %d: %w", from, to, err)
	}
	for _, s := range sides {
		switch s.id {
		case from:
			j.from = s
		case to:
			j.to = s
		}
	}
	if j.from.source != SourceOffice || j.to.source != SourceHolliHop || !j.to.active {
		return Join{}, ErrNotJoinable
	}
	// Then the support records and their sessions, in the order every save in
	// the panel and the planner takes them.
	j.exec("lock the support teachers", `SELECT 1 FROM support_teachers WHERE teacher_id IN (@account, @card) ORDER BY teacher_id FOR UPDATE`)
	j.exec("lock the support sessions", `SELECT 1 FROM support_sessions WHERE teacher_id IN (@account, @card) ORDER BY id FOR UPDATE`)

	j.joinSignIn()
	j.joinSupport()
	j.joinRest()
	for _, r := range teacherRefs {
		j.move(r)
	}
	j.finish(by)
	if j.err != nil {
		return Join{}, fmt.Errorf("join %d to %d: %w", from, to, j.err)
	}
	return Join{AccountID: from, TeacherID: to, Dropped: j.dropped, Overlaps: len(j.overlap)}, nil
}

// move moves one column of teacherRefs.
func (j *joiner) move(r teacherRef) {
	what := r.Table + "." + r.Column
	where := ""
	if r.Where != "" {
		where = " AND " + r.Where
	}
	if r.Array {
		j.exec(what, fmt.Sprintf(`UPDATE %[1]s x SET %[2]s = CASE WHEN @card::int = ANY (x.%[2]s)
			THEN array_remove(x.%[2]s, @account::int) ELSE array_replace(x.%[2]s, @account::int, @card::int) END
			WHERE @account::int = ANY (x.%[2]s)%[3]s`, r.Table, r.Column, where))
		return
	}
	if len(r.Unique) > 0 {
		loses, stays := "@account::int", "@card::int"
		if r.AccountWins {
			loses, stays = stays, loses
		}
		same := make([]string, 0, len(r.Unique)+1)
		for _, c := range r.Unique {
			same = append(same, "y."+c+" = x."+c)
		}
		if r.Where != "" {
			same = append(same, strings.ReplaceAll(r.Where, "x.", "y."))
		}
		j.exec(what, fmt.Sprintf(`DELETE FROM %[1]s x USING %[1]s y WHERE x.%[2]s = %[3]s AND y.%[2]s = %[4]s AND %[5]s%[6]s`,
			r.Table, r.Column, loses, stays, strings.Join(same, " AND "), where))
	}
	j.exec(what, fmt.Sprintf(`UPDATE %[1]s x SET %[2]s = @card::int WHERE x.%[2]s = @account::int%[3]s`, r.Table, r.Column, where))
}

// credential is a person's credentials row (empty when they have none).
type joinCredential struct {
	username, hash, email, photo *string
	changed, locked              *time.Time
	failed                       int32
	chosen                       bool
}

// joinSignIn joins how they sign in: credentials, the Telegram account, and
// when the card's active period began (sessions and passwords older than it
// don't count, spec 7).
func (j *joiner) joinSignIn() {
	read := func(s joinSide) (c joinCredential) {
		if j.err != nil {
			return c
		}
		err := j.tx.QueryRow(j.ctx, `SELECT username, password_hash, email, photo_id, password_changed_at, locked_until, failed_attempts, photo_chosen
			FROM credentials WHERE person_kind = 'teacher' AND person_id = $1 FOR UPDATE`, s.id).
			Scan(&c.username, &c.hash, &c.email, &c.photo, &c.changed, &c.locked, &c.failed, &c.chosen)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			j.err = fmt.Errorf("credentials: %w", err)
		}
		// A password from before the active period is not a password.
		if c.hash != nil && (c.changed == nil || c.changed.Before(s.activated)) {
			c.hash, c.changed = nil, nil
		}
		return c
	}
	account, card := read(j.from), read(j.to)
	if !j.from.active {
		// Switched off: they were signed out for good, like someone who left
		// and comes back.
		account.hash, account.changed = nil, nil
	}
	win, lose := account, card
	if !j.from.active {
		win, lose = card, account
	}
	pick := func(what string, w, l *string) *string {
		if w == nil {
			return l
		}
		if l != nil {
			j.dropped = append(j.dropped, what)
		}
		return w
	}
	out := joinCredential{username: pick("username", win.username, lose.username), email: pick("email", win.email, lose.email),
		failed: max(win.failed, lose.failed), locked: win.locked}
	if out.hash = pick("password", win.hash, lose.hash); out.hash != nil {
		if out.changed = win.changed; win.hash == nil {
			out.changed = lose.changed
		}
	}
	if out.locked == nil || (lose.locked != nil && lose.locked.After(*out.locked)) {
		out.locked = lose.locked
	}
	out.photo, out.chosen = win.photo, win.chosen
	if win.photo == nil && !win.chosen {
		out.photo, out.chosen = lose.photo, lose.chosen
	} else if lose.photo != nil {
		j.dropped = append(j.dropped, "photo")
	}
	j.exec("credentials", `DELETE FROM credentials WHERE person_kind = 'teacher' AND person_id IN (@account, @card)`)
	j.exec("credentials", `INSERT INTO credentials (person_kind, person_id, username, password_hash, password_changed_at, failed_attempts,
			locked_until, email, photo_id, photo_chosen)
		VALUES ('teacher', @card, @username, @hash, @changed, @failed, @locked, @email, @photo, @chosen)`,
		pgx.NamedArgs{"username": out.username, "hash": out.hash, "changed": out.changed, "failed": out.failed, "locked": out.locked,
			"email": out.email, "photo": out.photo, "chosen": out.chosen})
	for _, p := range []*string{win.photo, lose.photo} {
		if p != nil && (out.photo == nil || *p != *out.photo) {
			j.exec("photo", `DELETE FROM photos WHERE id = @photo`, pgx.NamedArgs{"photo": *p})
		}
	}

	// One Telegram account each.
	loser := "@card::int"
	if !j.from.active {
		loser = "@account::int"
	}
	var both bool
	j.scan("telegram", `SELECT count(*) = 2 FROM telegram_links WHERE person_kind = 'teacher' AND person_id IN (@account::int, @card::int)`, &both)
	if both {
		j.dropped = append(j.dropped, "telegram")
		j.exec("telegram", `DELETE FROM telegram_links WHERE person_kind = 'teacher' AND person_id = `+loser+``)
	}
	j.exec("telegram", `UPDATE telegram_links SET person_id = @card::int WHERE person_kind = 'teacher' AND person_id = @account::int`)

	// The sessions of either stay good: the card's active period begins
	// where the earlier of the two did, and what was dead before stays dead.
	j.exec("sessions", `UPDATE auth_sessions s SET revoked_at = now() FROM teachers t
		WHERE s.person_kind = 'teacher' AND s.person_id = t.id AND t.id IN (@account, @card) AND s.revoked_at IS NULL
		  AND (s.created_at < t.activated_at OR t.deactivated_at IS NOT NULL)`)
	if j.from.active {
		j.exec("active period", `UPDATE teachers t SET activated_at = least(t.activated_at, a.activated_at) FROM teachers a
			WHERE t.id = @card::int AND a.id = @account::int`)
	}
}

// joinSupport joins the support role and what hangs on it. When both have
// it, the profile and the hours are the account's, unless the account's role
// is ended and the card's isn't; every session, request and rating stays.
func (j *joiner) joinSupport() {
	var account, card, accountEnded, cardEnded bool
	j.scan("support role", `SELECT coalesce(bool_or(teacher_id = @account::int), false), coalesce(bool_or(teacher_id = @card::int), false),
			coalesce(bool_or(teacher_id = @account::int AND ended_at IS NOT NULL AND NOT active), false),
			coalesce(bool_or(teacher_id = @card::int AND ended_at IS NOT NULL AND NOT active), false)
		FROM support_teachers WHERE teacher_id IN (@account::int, @card::int)`, &account, &card, &accountEnded, &cardEnded)
	if j.err != nil {
		return
	}
	if account && !card {
		j.exec("support role", `INSERT INTO support_teachers (teacher_id, office_id, headline, bio, subjects, languages, room, meeting_link,
				notice_hours, active, added_by, created_at, updated_at, ended_at, ended_by)
			SELECT @card::int, office_id, headline, bio, subjects, languages, room, meeting_link, notice_hours, active, added_by, created_at,
				updated_at, ended_at, ended_by
			FROM support_teachers WHERE teacher_id = @account::int`)
	}
	if account && card {
		loser := j.to.id
		if accountEnded && !cardEnded {
			loser = j.from.id
		}
		j.dropped = append(j.dropped, "support_profile")
		if j.err == nil {
			// What the other profile said, for the log.
			var raw []byte
			if err := j.tx.QueryRow(j.ctx, `SELECT to_jsonb(s) - 'teacher_id' - 'updated_at' || jsonb_build_object('hours',
					(SELECT coalesce(jsonb_agg(jsonb_build_object('weekday', h.weekday, 'starts', h.starts, 'ends', h.ends) ORDER BY h.weekday, h.starts), '[]')
					   FROM support_hours h WHERE h.teacher_id = s.teacher_id))
				FROM support_teachers s WHERE s.teacher_id = $1`, loser).Scan(&raw); err != nil {
				j.err = fmt.Errorf("support profile: %w", err)
			} else if err := json.Unmarshal(raw, &j.lost); err != nil {
				j.err = fmt.Errorf("support profile: %w", err)
			}
		}
		j.exec("support hours", `DELETE FROM support_hours WHERE teacher_id = @loser`, pgx.NamedArgs{"loser": loser})
		if loser == j.to.id {
			j.exec("support role", `UPDATE support_teachers t SET office_id = a.office_id, headline = a.headline, bio = a.bio, subjects = a.subjects,
					languages = a.languages, room = a.room, meeting_link = a.meeting_link, notice_hours = a.notice_hours, active = a.active,
					added_by = a.added_by, created_at = least(t.created_at, a.created_at), updated_at = now(), ended_at = a.ended_at, ended_by = a.ended_by
				FROM support_teachers a WHERE t.teacher_id = @card::int AND a.teacher_id = @account::int`)
		}
		j.findOverlaps()
		// One waiting request for a topic: the account's later one gives way
		// to the one with the card.
		j.exec("support requests", `UPDATE support_requests r SET status = 'cancelled', cancelled_by = 'admin',
				cancel_reason = 'You asked this teacher for it twice: your other request waits.', updated_at = now()
			WHERE r.teacher_id = @account::int AND r.status = 'waiting' AND EXISTS (SELECT 1 FROM support_requests o
				WHERE o.teacher_id = @card::int AND o.status = 'waiting' AND o.student_client_id = r.student_client_id AND o.topic_id = r.topic_id)`)
	}
	j.exec("support hours", `UPDATE support_hours SET teacher_id = @card::int WHERE teacher_id = @account::int`)
	j.exec("support requests", `UPDATE support_requests SET teacher_id = @card::int WHERE teacher_id = @account::int`)

	// Nobody is their own support teacher, and a teacher has one.
	j.scan("attachments", `SELECT EXISTS (SELECT 1 FROM support_attachments
		WHERE teacher_id IN (@card, @account) AND support_teacher_id IN (@card, @account))`, &j.served)
	j.exec("attachments", `DELETE FROM support_attachments WHERE (teacher_id = @card::int AND support_teacher_id = @account::int)
		OR (teacher_id = @account::int AND support_teacher_id = @card::int)`)
	j.exec("attachments", `DELETE FROM support_attachments a WHERE a.teacher_id = @account::int
		AND EXISTS (SELECT 1 FROM support_attachments o WHERE o.teacher_id = @card::int)`)
	j.exec("attachments", `UPDATE support_attachments SET support_teacher_id = @card::int WHERE support_teacher_id = @account::int`)
	j.exec("attachments", `UPDATE support_attachments SET teacher_id = @card::int WHERE teacher_id = @account::int`)

	// Clashes: a pair is kept with the smaller id first, and once while open
	// (the next look finds an open one again).
	j.exec("clashes", `DELETE FROM support_clashes WHERE (teacher_a = @account::int AND teacher_b = @card::int) OR (teacher_a = @card::int AND teacher_b = @account::int)`)
	j.exec("clashes", `UPDATE support_clashes c SET resolved_at = now()
		WHERE c.resolved_at IS NULL AND @account::int IN (c.support_teacher_id, c.teacher_a, c.teacher_b) AND EXISTS (SELECT 1 FROM support_clashes o
			WHERE o.resolved_at IS NULL AND o.id <> c.id
			  AND o.support_teacher_id = CASE c.support_teacher_id WHEN @account::int THEN @card::int ELSE c.support_teacher_id END
			  AND o.teacher_a = least(CASE c.teacher_a WHEN @account::int THEN @card::int ELSE c.teacher_a END, CASE c.teacher_b WHEN @account::int THEN @card::int ELSE c.teacher_b END)
			  AND o.teacher_b = greatest(CASE c.teacher_a WHEN @account::int THEN @card::int ELSE c.teacher_a END, CASE c.teacher_b WHEN @account::int THEN @card::int ELSE c.teacher_b END))`)
	j.exec("clashes", `UPDATE support_clashes c SET
			support_teacher_id = CASE c.support_teacher_id WHEN @account::int THEN @card::int ELSE c.support_teacher_id END,
			teacher_a = least(CASE c.teacher_a WHEN @account::int THEN @card::int ELSE c.teacher_a END, CASE c.teacher_b WHEN @account::int THEN @card::int ELSE c.teacher_b END),
			teacher_b = greatest(CASE c.teacher_a WHEN @account::int THEN @card::int ELSE c.teacher_a END, CASE c.teacher_b WHEN @account::int THEN @card::int ELSE c.teacher_b END)
		WHERE @account::int IN (c.support_teacher_id, c.teacher_a, c.teacher_b)`)
}

// findOverlaps finds the planned lessons of the two that meet. Both stay: the
// teacher is told, and the panel shows them.
func (j *joiner) findOverlaps() {
	if j.err != nil {
		return
	}
	rows, err := j.tx.Query(j.ctx, `SELECT greatest(a.starts_at, c.starts_at), ARRAY[ta.name, tc.name]
		FROM support_sessions a
		JOIN support_sessions c ON c.teacher_id = @card AND c.status = 'scheduled' AND c.starts_at < a.ends_at AND a.starts_at < c.ends_at
		JOIN support_topics ta ON ta.id = a.topic_id
		JOIN support_topics tc ON tc.id = c.topic_id
		WHERE a.teacher_id = @account AND a.status = 'scheduled' AND a.ends_at > now() AND c.ends_at > now()
		ORDER BY 1`, pgx.NamedArgs{"account": j.from.id, "card": j.to.id})
	if err == nil {
		j.overlap, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (o overlap, err error) {
			err = r.Scan(&o.StartsAt, &o.Topics)
			return o, err
		})
	}
	if err != nil {
		j.err = fmt.Errorf("lessons at one hour: %w", err)
		return
	}
	if len(j.overlap) == 0 {
		return
	}
	j.exec("tell of lessons at one hour", `INSERT INTO notifications (person_kind, person_id, kind, title, body, link)
		VALUES ('teacher', @card, 'support', 'Two support lessons at one hour', @body, '/support')`,
		pgx.NamedArgs{"body": "Your two accounts are one now, and some planned lessons are at the same hour. " +
			"Both are kept: open your lessons and cancel one of each two."})
}

// joinRest joins the panel's access (the card's own role stays), the Arena's
// player (the card's stays; the other's matches stay in the opponents'
// histories, as when anyone goes) and what the sync said of them.
func (j *joiner) joinRest() {
	j.exec("panel access", `INSERT INTO admin_access (member_type, member_id, name, office_ids, granted_at, last_login_at, role)
		SELECT member_type, @card::int, name, office_ids, granted_at, last_login_at, role FROM admin_access
		WHERE member_type = 'Teacher' AND member_id = @account::int ON CONFLICT DO NOTHING`)
	j.exec("panel sessions", `UPDATE admin_sessions SET member_id = @card::int WHERE member_type = 'Teacher' AND member_id = @account::int`)
	j.exec("panel access", `DELETE FROM admin_access WHERE member_type = 'Teacher' AND member_id = @account::int`)
	j.exec("arena", `UPDATE arena_players p SET person_id = @card::int WHERE p.person_kind = 'teacher' AND p.person_id = @account::int
		AND NOT EXISTS (SELECT 1 FROM arena_players o WHERE o.person_kind = 'teacher' AND o.person_id = @card::int)`)
	j.exec("arena", `DELETE FROM arena_players WHERE person_kind = 'teacher' AND person_id = @account::int`)
	j.exec("issues", `UPDATE data_quality_issues SET resolved_at = now() WHERE person_kind = 'teacher' AND resolved_at IS NULL
		AND (person_id = @account::int OR (person_id = @card::int AND kind = 'support_account_conflict'))`)
	j.exec("issues", `UPDATE data_quality_issues SET person_id = @card::int WHERE person_kind = 'teacher' AND person_id = @account::int`)
	j.exec("books", `UPDATE library_progress t SET page = greatest(t.page, f.page), opened_at = least(t.opened_at, f.opened_at),
			updated_at = greatest(t.updated_at, f.updated_at)
		FROM library_progress f WHERE t.person_kind = 'teacher' AND f.person_kind = 'teacher' AND t.person_id = @card::int AND f.person_id = @account::int
			AND t.book_id = f.book_id`)
}

// finish keeps the names the person chose for themselves, writes the log and
// removes the account's row (the guard of 00093 lets only this one go).
func (j *joiner) finish(by string) {
	first := "t"
	if j.from.active {
		first = "a"
	}
	second := map[string]string{"t": "a", "a": "t"}[first]
	j.exec("names", fmt.Sprintf(`UPDATE teachers t SET first_name_custom = coalesce(%[1]s.first_name_custom, %[2]s.first_name_custom),
			last_name_custom = coalesce(%[1]s.last_name_custom, %[2]s.last_name_custom), created_at = least(t.created_at, a.created_at), updated_at = now()
		FROM teachers a WHERE t.id = @card::int AND a.id = @account::int`, first, second))
	slices.Sort(j.dropped)
	detail := map[string]any{"account_id": j.from.id}
	if len(j.dropped) > 0 {
		detail["dropped"] = j.dropped
	}
	if j.lost != nil {
		detail["other_profile"] = j.lost
	}
	if len(j.overlap) > 0 {
		detail["overlaps"] = j.overlap
	}
	if j.served {
		detail["served_each_other"] = true
	}
	raw, err := json.Marshal(detail)
	if err != nil && j.err == nil {
		j.err = err
	}
	j.exec("log", `INSERT INTO support_log (teacher_id, by_name, action, detail) VALUES (@card, @by, 'joined', @detail::jsonb)`,
		pgx.NamedArgs{"by": by, "detail": string(raw)})
	j.exec("support role", `DELETE FROM support_teachers WHERE teacher_id = @account`)
	j.exec("remove the account", `SELECT set_config('makonbook.joining_teacher', @account::int::text, true)`)
	if j.err != nil {
		return
	}
	tag, err := j.tx.Exec(j.ctx, `DELETE FROM teachers WHERE id = $1 AND source = 'office'`, j.from.id)
	if err == nil && tag.RowsAffected() != 1 {
		err = errors.New("the account's row is still there")
	}
	if err != nil {
		j.err = fmt.Errorf("remove the account: %w", err)
	}
	j.exec("remove the account", `SELECT set_config('makonbook.joining_teacher', '', true)`)
}

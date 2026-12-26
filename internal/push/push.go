// Package push takes what the notifications table holds to people's phones
// (spec 39): which phone belongs to whom, what each person switched off, a
// parent's list, and the pusher that sends through Expo's push service.
//
// Nothing here decides what is worth telling: the features write their
// notifications (their own inserts, or Notify), and a row with pushed_at NULL
// is the pusher's to take.
package push

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/push/pushdb"
)

// Who a notification is for. A parent has no account: theirs are kept under
// the child's client id.
const (
	KindStudent = "student"
	KindTeacher = "teacher"
	KindParent  = "parent"
)

// Categories: what a person can switch off, one by one (spec 39.5). A
// notification's category is its own, or follows from whose it is and its kind.
const (
	CatHomework   = "homework"   // new work from a teacher, and its deadlines; a teacher's: reminders to give homework (spec 46.9)
	CatExams      = "exams"      // mid-term and final exams: times, results, re-checks
	CatSupport    = "support"    // support lessons
	CatRating     = "rating"     // a teacher's rating of a lesson
	CatClasses    = "classes"    // a class starts soon
	CatReminders  = "reminders"  // the streak
	CatNews       = "news"       // a new mock test, a competition
	CatArena      = "arena"      // challenges, friends, cups
	CatArenaChat  = "arena_chat" // a friend's message
	CatTeaching   = "teaching"   // a teacher's own work: ratings due, re-checks, support requests
	CatAttendance = "attendance" // a parent: the child was absent or late
	CatOffice     = "office"     // a parent: the office answered
)

var categories = map[string][]string{
	KindStudent: {CatHomework, CatExams, CatSupport, CatRating, CatClasses, CatReminders, CatNews, CatArena, CatArenaChat},
	KindTeacher: {CatTeaching, CatHomework, CatArena, CatArenaChat},
	KindParent:  {CatAttendance, CatHomework, CatRating, CatExams, CatOffice},
}

// Categories are the ones a person of this kind can switch off, in the order
// the app lists them.
func Categories(personKind string) []string { return categories[personKind] }

// CategoryOf is a notification's category: its own when it has one the person
// can switch off, else what its kind means for them.
func CategoryOf(personKind, kind, own string) string {
	if own != "" && slices.Contains(categories[personKind], own) {
		return own
	}
	switch personKind {
	case KindTeacher:
		if kind == "arena" {
			return CatArena
		}
		return CatTeaching
	case KindParent:
		switch kind {
		case "attendance":
			return CatAttendance
		case "rating":
			return CatRating
		case "exam":
			return CatExams
		case "homework":
			return CatHomework // the support teacher's check: not done (spec 43.4)
		}
		return CatOffice
	}
	switch kind {
	case "assignment":
		return CatHomework
	case "exam":
		return CatExams
	case "support":
		return CatSupport
	case "rating":
		return CatRating
	case "arena":
		return CatArena
	case "attendance":
		return CatClasses
	case "reminder":
		return CatReminders
	}
	return CatNews
}

// onlyNow: what is worth knowing only at the moment (a challenge, a message).
// In the quiet hours it is dropped, not kept for the morning.
func onlyNow(category string) bool { return category == CatArena || category == CatArenaChat }

// Errors a caller can act on.
var (
	ErrInvalidToken = errors.New("not an Expo push token")
	ErrInvalid      = errors.New("invalid")
)

// Invalid says what is wrong with what was sent.
type Invalid struct{ Message string }

func (e *Invalid) Error() string        { return e.Message }
func (e *Invalid) Is(target error) bool { return target == ErrInvalid }

type Service struct {
	pool *pgxpool.Pool
}

func NewService(pool *pgxpool.Pool) *Service { return &Service{pool: pool} }

// Device is a phone as it registers itself.
type Device struct {
	Token      string   `json:"token"`
	Platform   string   `json:"platform"`
	Lang       string   `json:"lang"`
	Channels   []string `json:"channels"`
	AppVersion string   `json:"app_version"`
}

var (
	tokenShape   = regexp.MustCompile(`^Expo(nent)?PushToken\[[A-Za-z0-9_\-:]{1,256}\]$`)
	channelShape = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
)

func (d *Device) check() error {
	d.Token = strings.TrimSpace(d.Token)
	if !tokenShape.MatchString(d.Token) {
		return ErrInvalidToken
	}
	if d.Platform != "ios" && d.Platform != "android" {
		return &Invalid{`platform is "ios" or "android"`}
	}
	switch d.Lang {
	case "":
		d.Lang = "en"
	case "en", "uz", "ru":
	default:
		return &Invalid{`lang is "en", "uz" or "ru"`}
	}
	if len(d.Channels) > 32 {
		return &Invalid{"too many channels"}
	}
	for _, c := range d.Channels {
		if !channelShape.MatchString(c) {
			return &Invalid{"a channel is a short name in small letters"}
		}
	}
	if d.Channels == nil {
		d.Channels = []string{}
	}
	if len(d.AppVersion) > 32 {
		return &Invalid{"app_version is too long"}
	}
	return nil
}

// RegisterPerson ties the phone to a student's or teacher's session. A phone
// notifies for what it shows: the same phone under any other session stops.
func (s *Service) RegisterPerson(ctx context.Context, sessionID int64, d Device) error {
	if err := d.check(); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := pushdb.New(tx)
		if err := q.DropTokenElsewhere(ctx, pushdb.DropTokenElsewhereParams{Token: d.Token, AuthSessionID: sessionID}); err != nil {
			return err
		}
		return q.UpsertPersonDevice(ctx, pushdb.UpsertPersonDeviceParams{Token: d.Token, AuthSessionID: sessionID,
			Platform: d.Platform, Lang: d.Lang, Channels: d.Channels, AppVersion: d.AppVersion})
	})
}

// RegisterParent ties the phone to a parent's session for one child. The
// other children on the same phone keep theirs; whoever was signed in on it
// stops.
func (s *Service) RegisterParent(ctx context.Context, sessionID int64, d Device) error {
	if err := d.check(); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := pushdb.New(tx)
		if err := q.DropTokenOfPeople(ctx, d.Token); err != nil {
			return err
		}
		return q.UpsertParentDevice(ctx, pushdb.UpsertParentDeviceParams{Token: d.Token, ParentSessionID: sessionID,
			Platform: d.Platform, Lang: d.Lang, Channels: d.Channels, AppVersion: d.AppVersion})
	})
}

func (s *Service) UnregisterPerson(ctx context.Context, sessionID int64) error {
	return pushdb.New(s.pool).DeletePersonDevice(ctx, sessionID)
}

func (s *Service) UnregisterParent(ctx context.Context, sessionID int64) error {
	return pushdb.New(s.pool).DeleteParentDevice(ctx, sessionID)
}

// Settings is what a person has switched on: every category of theirs, and
// whether the night stays quiet.
type Settings struct {
	Categories []CategorySetting `json:"categories"`
	QuietHours bool              `json:"quiet_hours"`
}

type CategorySetting struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

// Settings of a person (device ""), or of a parent's phone for a child.
func (s *Service) Settings(ctx context.Context, personKind string, personID int32, device string) (Settings, error) {
	row, err := pushdb.New(s.pool).Prefs(ctx, pushdb.PrefsParams{PersonKind: personKind, PersonID: personID, DeviceID: device})
	if errors.Is(err, pgx.ErrNoRows) {
		row, err = pushdb.PrefsRow{Quiet: true}, nil
	}
	if err != nil {
		return Settings{}, err
	}
	out := Settings{QuietHours: row.Quiet, Categories: make([]CategorySetting, 0, len(categories[personKind]))}
	for _, c := range categories[personKind] {
		out.Categories = append(out.Categories, CategorySetting{ID: c, Enabled: !slices.Contains(row.Muted, c)})
	}
	return out, nil
}

// SettingsChange is what a person changes: the categories named, and the
// quiet hours when given. What isn't named stays.
type SettingsChange struct {
	Categories []CategorySetting `json:"categories"`
	QuietHours *bool             `json:"quiet_hours"`
}

func (s *Service) SaveSettings(ctx context.Context, personKind string, personID int32, device string, in SettingsChange) (Settings, error) {
	cur, err := s.Settings(ctx, personKind, personID, device)
	if err != nil {
		return Settings{}, err
	}
	for _, c := range in.Categories {
		i := slices.IndexFunc(cur.Categories, func(x CategorySetting) bool { return x.ID == c.ID })
		if i < 0 {
			return Settings{}, &Invalid{"unknown category " + c.ID}
		}
		cur.Categories[i].Enabled = c.Enabled
	}
	if in.QuietHours != nil {
		cur.QuietHours = *in.QuietHours
	}
	muted := []string{}
	for _, c := range cur.Categories {
		if !c.Enabled {
			muted = append(muted, c.ID)
		}
	}
	err = pushdb.New(s.pool).SavePrefs(ctx, pushdb.SavePrefsParams{PersonKind: personKind, PersonID: personID,
		DeviceID: device, Muted: muted, Quiet: cur.QuietHours})
	return cur, err
}

// ParentNotification is one row of a parent's list, in their language.
type ParentNotification struct {
	ID        int64     `json:"id"`
	Kind      string    `json:"kind"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	Link      *string   `json:"link"`
	CreatedAt time.Time `json:"created_at"`
	Read      bool      `json:"read"`
}

// ParentNotifications are the child's latest notifications for this phone,
// newest first, and how many of them it has not read.
func (s *Service) ParentNotifications(ctx context.Context, student int32, device, lang string) ([]ParentNotification, int, error) {
	q := pushdb.New(s.pool)
	rows, err := q.ParentNotifications(ctx, pushdb.ParentNotificationsParams{StudentClientID: student, DeviceID: device})
	if err != nil {
		return nil, 0, err
	}
	upto, err := q.ParentReadUpto(ctx, pushdb.ParentReadUptoParams{StudentClientID: student, DeviceID: device})
	if err != nil {
		return nil, 0, err
	}
	out := make([]ParentNotification, 0, len(rows))
	for _, r := range rows {
		title, body := inLang(r.Title, r.Body, r.Texts, lang)
		n := ParentNotification{ID: r.ID, Kind: r.Kind, Title: title, Body: body, CreatedAt: r.CreatedAt.Time.UTC(), Read: r.ID <= upto}
		if r.Link.Valid {
			n.Link = &r.Link.String
		}
		out = append(out, n)
	}
	unread, err := q.ParentUnread(ctx, pushdb.ParentUnreadParams{StudentClientID: student, DeviceID: device, ReadUpto: upto})
	return out, int(unread), err
}

// ParentUnread is how many of the child's notifications this phone has not read.
func (s *Service) ParentUnread(ctx context.Context, student int32, device string) (int, error) {
	q := pushdb.New(s.pool)
	upto, err := q.ParentReadUpto(ctx, pushdb.ParentReadUptoParams{StudentClientID: student, DeviceID: device})
	if err != nil {
		return 0, err
	}
	n, err := q.ParentUnread(ctx, pushdb.ParentUnreadParams{StudentClientID: student, DeviceID: device, ReadUpto: upto})
	return int(n), err
}

// ParentRead marks everything up to a notification read on this phone, and
// says how many are unread now.
func (s *Service) ParentRead(ctx context.Context, student int32, device string, upto int64) (int, error) {
	q := pushdb.New(s.pool)
	if err := q.SetParentRead(ctx, pushdb.SetParentReadParams{StudentClientID: student, DeviceID: device, ReadUpto: upto}); err != nil {
		return 0, err
	}
	now, err := q.ParentReadUpto(ctx, pushdb.ParentReadUptoParams{StudentClientID: student, DeviceID: device})
	if err != nil {
		return 0, err
	}
	unread, err := q.ParentUnread(ctx, pushdb.ParentUnreadParams{StudentClientID: student, DeviceID: device, ReadUpto: now})
	return int(unread), err
}

// Text is a notification's words in one language.
type Text struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

// inLang picks a notification's words for a language: its texts' entry, or
// the title and body it was written with.
func inLang(title, body string, texts []byte, lang string) (string, string) {
	if len(texts) == 0 || lang == "" {
		return title, body
	}
	var all map[string]Text
	if json.Unmarshal(texts, &all) != nil {
		return title, body
	}
	if t, ok := all[lang]; ok && t.Title != "" {
		return t.Title, t.Body
	}
	return title, body
}

// Notice is something to tell a person: the features' way to write a
// notification that carries more than a title, body and link.
type Notice struct {
	PersonKind string // KindStudent, KindTeacher or KindParent (PersonID: the child's client id)
	PersonID   int32
	Kind       string // the notifications.kind
	Title      string
	Body       string
	Link       string          // a path in the web app, or "/parent/…" for a parent
	Texts      map[string]Text // other languages of Title and Body
	Category   string          // "" follows from Kind
	DeviceID   string          // a parent's phone, when it is for that phone alone
	PushOnly   bool            // not kept in the list
	Collapse   string          // a later one with the same key replaces this one on the phone
	Dedup      string          // the same event is told once
	Assignment pgtype.UUID     // the work from a teacher it is about: deleted with it
	NotBefore  time.Time       // zero: now
	Expires    time.Time       // zero: a day after it was written
}

// Notify writes a notice, in the caller's transaction when db is one. It says
// whether the row was written: false when the same Dedup was told before.
func Notify(ctx context.Context, db pushdb.DBTX, n Notice) (bool, error) {
	p := pushdb.InsertNotificationParams{PersonKind: n.PersonKind, PersonID: n.PersonID, Kind: n.Kind,
		Title: n.Title, Body: n.Body, Link: text(n.Link), Inbox: !n.PushOnly, Category: text(n.Category),
		DeviceID: text(n.DeviceID), CollapseKey: text(n.Collapse), DedupKey: text(n.Dedup),
		NotBefore: stamp(n.NotBefore), ExpiresAt: stamp(n.Expires), AssignmentID: n.Assignment}
	if len(n.Texts) > 0 {
		b, err := json.Marshal(n.Texts)
		if err != nil {
			return false, err
		}
		p.Texts = b
	}
	rows, err := pushdb.New(db).InsertNotification(ctx, p)
	return rows > 0, err
}

func text(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }

func stamp(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: !t.IsZero()} }

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

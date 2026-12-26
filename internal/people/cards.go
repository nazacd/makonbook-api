package people

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/people/peopledb"
	"github.com/nazacd/makonbook-api/internal/platform/names"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
)

// What parents see of their child's teachers (spec 12.7), decided here alone:
// for the parents, the teacher's own profile and the office's list.

// TeacherCard is a working HolliHop teacher as parents see them; "" for what
// there is none of.
type TeacherCard struct {
	ID       int32
	Name     string
	Phone    string // E.164: only a number nobody else has
	Telegram string // without the @, confirmed by the teacher
	PhotoID  string // the school's portrait

	// Not for parents: a username the teacher hasn't confirmed, HolliHop's
	// number as typed, and who else has the numbers when none is shown.
	ToConfirm string
	raw       string
	others    []peopledb.NumberHoldersRow
}

// key is what numbers are compared by: the last nine digits, which are an
// Uzbek number without its country code.
func key(phone string) string {
	digits := strings.Map(func(r rune) rune {
		if r < '0' || r > '9' {
			return -1
		}
		return r
	}, phone)
	if len(digits) < 9 {
		return ""
	}
	return digits[len(digits)-9:]
}

// samePerson: the same words for a name, in any order.
func samePerson(a, b string) bool {
	x, y := strings.Fields(names.Plain(a)), strings.Fields(names.Plain(b))
	slices.Sort(x)
	slices.Sort(y)
	return len(x) > 0 && slices.Equal(x, y)
}

// TeacherCards are the cards of those of the teachers who have one, by id.
//
// A number is shown only when nobody else at the school has it: people have
// given a colleague's, their child's or a relative's. HolliHop's comes first,
// then the staff list's. Someone else's entry that is this teacher's own
// (their row on the staff list, or the same name) doesn't count; a parent's
// always does.
func (d *Directory) TeacherCards(ctx context.Context, ids []int32) (map[int32]TeacherCard, error) {
	rows, err := d.q.TeacherCards(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("teachers' cards: %w", err)
	}
	numbers := map[int32][]string{} // E.164, HolliHop's first
	keys := map[string]bool{}
	for _, r := range rows {
		for _, raw := range []string{r.PhoneRaw, r.StaffPhone} {
			if n, ok := NormalizePhone(raw); ok && !slices.Contains(numbers[r.ID], n) {
				numbers[r.ID] = append(numbers[r.ID], n)
				keys[key(n)] = true
			}
		}
	}
	holders := map[string][]peopledb.NumberHoldersRow{}
	if len(keys) > 0 {
		list, err := d.q.NumberHolders(ctx, slices.Collect(maps.Keys(keys)))
		if err != nil {
			return nil, fmt.Errorf("who has the teachers' numbers: %w", err)
		}
		for _, h := range list {
			holders[h.Key] = append(holders[h.Key], h)
		}
	}
	out := make(map[int32]TeacherCard, len(rows))
	for _, r := range rows {
		c := TeacherCard{ID: r.ID, Name: strings.TrimSpace(r.FirstName + " " + r.LastName), PhotoID: r.PhotoID, raw: r.PhoneRaw}
		if r.TelegramConfirmed {
			c.Telegram = r.TelegramUsername
		} else {
			c.ToConfirm = r.TelegramUsername
		}
		for _, n := range numbers[r.ID] {
			others := slices.DeleteFunc(slices.Clone(holders[key(n)]), func(h peopledb.NumberHoldersRow) bool {
				return h.Teacher == r.ID || h.Kind != "parent" && samePerson(h.Name, c.Name)
			})
			if len(others) == 0 {
				c.Phone, c.others = n, nil
				break
			}
			c.others = append(c.others, others...)
		}
		out[r.ID] = c
	}
	return out, nil
}

var telegramUsername = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{2,30}[A-Za-z0-9]$`)

// ParseTelegramUsername reads a username as people write it: name, @name or
// t.me/name. "" for an empty one; ok is false for what can't be one (4 to 32
// letters, digits and underscores, beginning with a letter).
func ParseTelegramUsername(s string) (name string, ok bool) {
	s = strings.TrimSpace(s)
	for _, p := range []string{"https://", "http://", "www."} {
		s = cutPrefixFold(s, p)
	}
	for _, host := range []string{"t.me/", "telegram.me/"} {
		if rest := cutPrefixFold(s, host); rest != s {
			s = strings.TrimSuffix(rest, "/")
			break
		}
	}
	s = strings.TrimPrefix(s, "@")
	return s, s == "" || telegramUsername.MatchString(s) && !strings.Contains(s, "__")
}

func cutPrefixFold(s, prefix string) string {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):]
	}
	return s
}

var (
	// ErrTelegramTaken: another teacher has confirmed that username.
	ErrTelegramTaken = errors.New("another teacher has this Telegram username")
	// ErrTelegramChanged: it isn't the one that is saved.
	ErrTelegramChanged = errors.New("another Telegram username is saved")
)

// SetTelegramUsername saves the username a teacher typed ("": none). Parents
// see it once the teacher has confirmed it. ErrNotFound for anyone but a
// teacher from HolliHop: parents see nobody else.
func (d *Directory) SetTelegramUsername(ctx context.Context, teacher int32, name string) error {
	if name != "" {
		taken, err := d.q.TelegramTaken(ctx, peopledb.TelegramTakenParams{Username: name, ID: teacher})
		if err != nil {
			return fmt.Errorf("telegram username taken: %w", err)
		}
		if taken {
			return ErrTelegramTaken
		}
	}
	n, err := d.q.SetTelegramUsername(ctx, peopledb.SetTelegramUsernameParams{ID: teacher, Username: pgtype.Text{String: name, Valid: name != ""}})
	return telegramResult(n, err, ErrNotFound)
}

// ConfirmTelegramUsername: the teacher opened its page and says it is theirs.
func (d *Directory) ConfirmTelegramUsername(ctx context.Context, teacher int32, name string) error {
	n, err := d.q.ConfirmTelegram(ctx, peopledb.ConfirmTelegramParams{ID: teacher, Username: name})
	return telegramResult(n, err, ErrTelegramChanged)
}

func telegramResult(n int64, err, none error) error {
	var pgErr *pgconn.PgError
	switch {
	case errors.As(err, &pgErr) && pgErr.Code == "23505": // two at one moment
		return ErrTelegramTaken
	case err != nil:
		return fmt.Errorf("telegram username: %w", err)
	case n == 0:
		return none
	}
	return nil
}

// IssuePhoneShared: somebody else has the number too (TeacherWithoutPhone).
const IssuePhoneShared = "phone_shared"

// NumberHolder is somebody else who has a teacher's number.
type NumberHolder struct {
	Kind string  `json:"kind"` // teacher, employee, student, parent, account
	Name *string `json:"name"` // a parent's: their child's; null for who the admin may not see
}

// TeacherWithoutPhone is a teacher whose students' parents see no number.
type TeacherWithoutPhone struct {
	ID     int32          `json:"id"`
	Name   string         `json:"name"`
	Phone  string         `json:"phone"` // as typed in HolliHop
	Kind   string         `json:"kind"`  // why: phone_missing, phone_invalid, phone_shared
	Others []NumberHolder `json:"others"`
	Groups string         `json:"groups"`
}

// TeachersWithoutPhone lists them for the office, of the given branches.
func (d *Directory) TeachersWithoutPhone(ctx context.Context, offices scope.Offices, today time.Time) ([]TeacherWithoutPhone, error) {
	rows, err := d.q.TeachingNow(ctx, peopledb.TeachingNowParams{Today: pgtype.Date{Time: today, Valid: true}, AllOffices: offices.All, OfficeIds: offices.List()})
	if err != nil {
		return nil, fmt.Errorf("teachers teaching now: %w", err)
	}
	groups := map[int32]string{}
	for _, r := range rows {
		groups[r.ID] = r.Groups
	}
	cards, err := d.TeacherCards(ctx, slices.Collect(maps.Keys(groups)))
	if err != nil {
		return nil, err
	}
	out := []TeacherWithoutPhone{}
	for id, c := range cards {
		if c.Phone != "" {
			continue
		}
		t := TeacherWithoutPhone{ID: id, Name: c.Name, Phone: c.raw, Groups: groups[id], Others: []NumberHolder{}}
		switch {
		case len(c.others) > 0:
			t.Kind = IssuePhoneShared
		case strings.TrimSpace(c.raw) == "":
			t.Kind = IssuePhoneMissing
		default:
			t.Kind = IssuePhoneInvalid
		}
		for _, h := range c.others {
			o := NumberHolder{Kind: h.Kind}
			if offices.All || slices.ContainsFunc(h.Offices, func(id int32) bool { return slices.Contains(offices.List(), id) }) {
				name := strings.TrimSpace(h.Name)
				o.Name = &name
			}
			t.Others = append(t.Others, o)
		}
		out = append(out, t)
	}
	slices.SortFunc(out, func(a, b TeacherWithoutPhone) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return int(a.ID - b.ID)
	})
	return out, nil
}

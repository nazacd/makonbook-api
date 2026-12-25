package people

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/people/peopledb"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
)

// What parents see of their child's teachers (spec 12.7). What it is made of
// is decided in the database, in the view teacher_cards (00105): the same for
// the parents, the teacher's own profile and the office's list.

// TeacherCard is a working HolliHop teacher as parents see them; "" for what
// there is none of.
type TeacherCard struct {
	ID       int32
	Name     string
	Phone    string // E.164
	Telegram string // without the @
	PhotoID  string // the school's portrait
}

// TeacherCards are the cards of those of the teachers who have one, by id.
func (d *Directory) TeacherCards(ctx context.Context, ids []int32) (map[int32]TeacherCard, error) {
	rows, err := d.q.TeacherCards(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("teachers' cards: %w", err)
	}
	out := make(map[int32]TeacherCard, len(rows))
	for _, r := range rows {
		out[r.TeacherID] = TeacherCard{ID: r.TeacherID, Name: strings.TrimSpace(r.FirstName + " " + r.LastName), Phone: r.Phone,
			Telegram: r.TelegramUsername, PhotoID: r.PhotoID}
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

// SetTelegramUsername sets the username parents see ("": none).
// ErrNotFound for anyone but a teacher from HolliHop: parents see nobody else.
func (d *Directory) SetTelegramUsername(ctx context.Context, teacher int32, name string) error {
	n, err := d.q.SetTelegramUsername(ctx, peopledb.SetTelegramUsernameParams{ID: teacher, Username: pgtype.Text{String: name, Valid: name != ""}})
	if err != nil {
		return fmt.Errorf("set telegram username: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// TeacherWithoutPhone is a teacher whose students' parents see no number.
type TeacherWithoutPhone struct {
	ID        int32  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Phone     string `json:"phone"` // as typed in HolliHop
	Kind      string `json:"kind"`  // what is wrong with it: phone_missing, phone_invalid, phone_duplicate, self_account_conflict
	Groups    string `json:"groups"`
}

// TeachersWithoutPhone lists them for the office, of the given branches.
func (d *Directory) TeachersWithoutPhone(ctx context.Context, offices scope.Offices, today time.Time) ([]TeacherWithoutPhone, error) {
	rows, err := d.q.TeachersWithoutPhone(ctx, peopledb.TeachersWithoutPhoneParams{Today: pgtype.Date{Time: today, Valid: true}, AllOffices: offices.All, OfficeIds: offices.List()})
	if err != nil {
		return nil, fmt.Errorf("teachers without a phone: %w", err)
	}
	out := make([]TeacherWithoutPhone, 0, len(rows))
	for _, r := range rows {
		out = append(out, TeacherWithoutPhone{ID: r.TeacherID, FirstName: r.FirstName, LastName: r.LastName, Phone: r.PhoneRaw, Kind: r.Kind, Groups: r.Groups})
	}
	return out, nil
}

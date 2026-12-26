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
	numbers   []string // E.164
	others    []peopledb.NumberHoldersRow
	said      ConfirmedPhone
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

func words(name string) []string {
	w := strings.Fields(names.Plain(name))
	slices.Sort(w)
	return slices.Compact(w)
}

// shared counts the words two names have in common.
func shared(a, b []string) (n int) {
	for _, w := range a {
		if slices.Contains(b, w) {
			n++
		}
	}
	return n
}

// samePerson: the same words for a name in any order; one of the two may have
// more of them (a patronymic).
func samePerson(a, b string) bool {
	x, y := words(a), words(b)
	n := shared(x, y)
	return n > 0 && len(x) == len(y) && n == len(x) || n >= 2 && n == min(len(x), len(y))
}

// sameFamily: one surname, whoever has it: Karimov, Karimova.
func sameFamily(a, b string) bool {
	stem := func(s string) string {
		s = names.Plain(s)
		for _, end := range []string{"ova", "eva", "ina"} {
			if strings.HasSuffix(s, end) {
				return strings.TrimSuffix(s, "a")
			}
		}
		return s
	}
	return len(stem(a)) >= 3 && stem(a) == stem(b)
}

// own: who has a teacher's number is the teacher themselves, or their child.
func own(h peopledb.NumberHoldersRow, id int32, first, last string) bool {
	name := first + " " + last
	switch h.Kind {
	case "student", "parent": // a child of theirs, or they study here too
		return sameFamily(h.Surname, last) || h.Kind == "student" && samePerson(h.Name, name)
	case "account": // people sign up under a shorter name
		return shared(words(h.Name), words(name)) > 0
	}
	return h.Teacher == id || samePerson(h.Name, name)
}

// TeacherCards are the cards of those of the teachers who have one, by id.
//
// A number is shown only when nobody else at the school has it, or the office
// said that it is the teacher's: people have given a colleague's or a
// relative's. HolliHop's comes first, then the staff list's. The teacher's own
// other entries, their child's and those of people who left don't count (own).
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
		c.numbers, c.said = numbers[r.ID], ConfirmedPhone{ID: r.ID, Name: c.Name, Phone: r.PhoneConfirmed, By: r.PhoneConfirmedBy, At: r.PhoneConfirmedAt.Time.UTC()}
		for _, n := range numbers[r.ID] {
			others := slices.DeleteFunc(slices.Clone(holders[key(n)]), func(h peopledb.NumberHoldersRow) bool { return own(h, r.ID, r.FirstName, r.LastName) })
			if len(others) == 0 || n == r.PhoneConfirmed {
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
	// Numbers are the ones the office can say are the teacher's, E.164.
	Numbers []string `json:"numbers"`
}

// ConfirmedPhone is a number the office said is the teacher's, though somebody
// else has it too.
type ConfirmedPhone struct {
	ID    int32     `json:"id"`
	Name  string    `json:"name"`
	Phone string    `json:"phone"`
	By    string    `json:"by"`
	At    time.Time `json:"at"`
}

// ErrNotTheirNumber: neither HolliHop nor the staff list has it for the teacher.
var ErrNotTheirNumber = errors.New("not one of the teacher's numbers")

// cardOf is the card of a teacher with a group in the branches now.
func (d *Directory) cardOf(ctx context.Context, offices scope.Offices, teacher int32, today time.Time) (TeacherCard, error) {
	cards, _, err := d.cardsOf(ctx, offices, today)
	if err != nil {
		return TeacherCard{}, err
	}
	c, ok := cards[teacher]
	if !ok {
		return TeacherCard{}, ErrNotFound
	}
	return c, nil
}

// cardsOf are the cards of the teachers with a group in the branches now, and
// their groups.
func (d *Directory) cardsOf(ctx context.Context, offices scope.Offices, today time.Time) (map[int32]TeacherCard, map[int32]string, error) {
	rows, err := d.q.TeachingNow(ctx, peopledb.TeachingNowParams{Today: pgtype.Date{Time: today, Valid: true}, AllOffices: offices.All, OfficeIds: offices.List()})
	if err != nil {
		return nil, nil, fmt.Errorf("teachers teaching now: %w", err)
	}
	groups := map[int32]string{}
	for _, r := range rows {
		groups[r.ID] = r.Groups
	}
	cards, err := d.TeacherCards(ctx, slices.Collect(maps.Keys(groups)))
	return cards, groups, err
}

// ConfirmPhone: the office says that one of the teacher's numbers is theirs,
// whoever else has it.
func (d *Directory) ConfirmPhone(ctx context.Context, offices scope.Offices, by string, teacher int32, phone string, today time.Time) error {
	c, err := d.cardOf(ctx, offices, teacher, today)
	if err != nil {
		return err
	}
	n, ok := NormalizePhone(phone)
	if !ok || !slices.Contains(c.numbers, n) {
		return ErrNotTheirNumber
	}
	return d.q.ConfirmPhone(ctx, peopledb.ConfirmPhoneParams{ID: teacher, Phone: text(&n), ByName: text(&by)})
}

// TakeBackPhone takes the office's word back.
func (d *Directory) TakeBackPhone(ctx context.Context, offices scope.Offices, teacher int32, today time.Time) error {
	c, err := d.cardOf(ctx, offices, teacher, today)
	if err != nil {
		return err
	}
	if c.said.Phone == "" {
		return ErrNotFound
	}
	return d.q.ConfirmPhone(ctx, peopledb.ConfirmPhoneParams{ID: teacher})
}

// ConfirmedPhones are the numbers the office said are the teachers', of the
// given branches, by name.
func (d *Directory) ConfirmedPhones(ctx context.Context, offices scope.Offices, today time.Time) ([]ConfirmedPhone, error) {
	cards, _, err := d.cardsOf(ctx, offices, today)
	if err != nil {
		return nil, err
	}
	out := []ConfirmedPhone{}
	for _, c := range cards {
		if c.said.Phone != "" {
			out = append(out, c.said)
		}
	}
	slices.SortFunc(out, func(a, b ConfirmedPhone) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// TeachersWithoutPhone lists them for the office, of the given branches.
func (d *Directory) TeachersWithoutPhone(ctx context.Context, offices scope.Offices, today time.Time) ([]TeacherWithoutPhone, error) {
	cards, groups, err := d.cardsOf(ctx, offices, today)
	if err != nil {
		return nil, err
	}
	out := []TeacherWithoutPhone{}
	for id, c := range cards {
		if c.Phone != "" {
			continue
		}
		t := TeacherWithoutPhone{ID: id, Name: c.Name, Phone: c.raw, Groups: groups[id], Others: []NumberHolder{}, Numbers: slices.Concat([]string{}, c.numbers)}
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

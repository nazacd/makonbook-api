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

	"github.com/jackc/pgx/v5"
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
	Phone    string // E.164: only a number nobody else has, or one the teacher shows
	Telegram string // without the @, confirmed by the teacher
	PhotoID  string // the school's portrait

	// Not for parents: a username the teacher hasn't confirmed, HolliHop's
	// number as typed, and who else has the numbers when none is shown.
	// ToShow is the number they sign in with, which they may let parents see
	// while the school's records give none; ShownByThem: they do.
	ToConfirm   string
	ToShow      string
	ShownByThem bool
	raw         string
	numbers     []string                    // E.164
	others      []peopledb.NumberHoldersRow // why none is shown
	family      []peopledb.NumberHoldersRow // who has the one shown too
	refused     bool                        // the office said that one isn't theirs
	said        SaidPhone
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

// own: who has a teacher's number is the teacher themselves: their row on the
// staff list, or an entry under the same first and last name.
func own(h peopledb.NumberHoldersRow, id int32, name string) bool {
	return h.Teacher == id || h.Kind != "parent" && samePerson(h.Name, name)
}

// family: a student of the school with the teacher's surname has the number, or
// their parent in HolliHop has it. Most likely it is the teacher's; it may be
// the other parent's, so the office sees it and can say so.
func family(h peopledb.NumberHoldersRow, last string) bool {
	return (h.Kind == "student" || h.Kind == "parent") && sameFamily(h.Surname, last)
}

// TeacherCards are the cards of those of the teachers who have one, by id.
//
// A number is shown only when nobody else at the school has it, or the office
// said that it is the teacher's: people have given a colleague's or a
// relative's. HolliHop's comes first, then the staff list's. The teacher's own
// other entries (own), their child's (family) and those of people who left don't
// count. One the office said isn't the teacher's is never shown.
//
// Where that gives none, the teacher may show the number they sign in with
// (ShowPhone): their own word for it, until they sign in with another or the
// office says that it isn't theirs.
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
		c.numbers = numbers[r.ID]
		c.said = SaidPhone{ID: r.ID, Name: c.Name, Phone: r.PhoneSaid, Theirs: r.PhoneSaidTheirs, By: r.PhoneSaidBy, At: r.PhoneSaidAt.Time.UTC()}
		for _, n := range c.numbers {
			said := n == r.PhoneSaid
			var others, relatives []peopledb.NumberHoldersRow
			for _, h := range holders[key(n)] {
				switch {
				case own(h, r.ID, c.Name):
				case family(h, r.LastName):
					relatives = append(relatives, h)
				default:
					others = append(others, h)
				}
			}
			switch {
			case said && !r.PhoneSaidTheirs:
				c.refused, c.others = true, slices.Concat(c.others, others, relatives)
				continue
			case !said && len(others) > 0:
				c.others = append(c.others, others...)
				continue
			case !said:
				c.family = relatives
			}
			c.Phone, c.refused, c.others = n, false, nil
			break
		}
		if own := r.LoginPhone; c.Phone == "" && own != "" && (own != r.PhoneSaid || r.PhoneSaidTheirs) {
			if !slices.Contains(c.numbers, own) {
				c.numbers = append(c.numbers, own) // for the office to say something of
			}
			if r.PhoneShown == own {
				// The office sees who else has it, as with a relative's.
				c.Phone, c.ShownByThem, c.family, c.refused, c.others = own, true, c.others, false, nil
			} else {
				c.ToShow = own
			}
		}
		out[r.ID] = c
	}
	return out, nil
}

// Portrait is the school's portrait of a teacher, "" for none.
func (d *Directory) Portrait(ctx context.Context, teacher int32) (string, error) {
	id, err := d.q.Portrait(ctx, teacher)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("portrait: %w", err)
	}
	return id, nil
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

// ErrPhoneChanged: the number isn't the one the teacher signs in with (any
// longer), or parents may not see it.
var ErrPhoneChanged = errors.New("not the number they sign in with")

// ShowPhone lets parents see the number the teacher signs in with, which the
// school's records don't give for them; "" takes it back. ErrNotFound for
// anyone but a teacher from HolliHop.
func (d *Directory) ShowPhone(ctx context.Context, teacher int32, phone string) error {
	cards, err := d.TeacherCards(ctx, []int32{teacher})
	if err != nil {
		return err
	}
	c, ok := cards[teacher]
	if !ok {
		return ErrNotFound
	}
	if phone != "" && phone != c.ToShow && (phone != c.Phone || !c.ShownByThem) {
		return ErrPhoneChanged
	}
	n, err := d.q.ShowPhone(ctx, peopledb.ShowPhoneParams{ID: teacher, Phone: pgtype.Text{String: phone, Valid: phone != ""}})
	if err != nil {
		return fmt.Errorf("show phone: %w", err)
	}
	if n == 0 {
		return ErrPhoneChanged
	}
	return nil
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

// IssuePhoneRefused: the office said that the number isn't the teacher's.
const IssuePhoneRefused = "phone_refused"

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
	Kind   string         `json:"kind"`  // why: phone_missing, phone_invalid, phone_shared, phone_refused
	Others []NumberHolder `json:"others"`
	Groups string         `json:"groups"`
	// Numbers are the ones the office can say are the teacher's, E.164.
	Numbers []string `json:"numbers"`
}

// SaidPhone is what the office said of a teacher's number that somebody else
// has too: that it is the teacher's, or that it isn't.
type SaidPhone struct {
	ID     int32     `json:"id"`
	Name   string    `json:"name"`
	Phone  string    `json:"phone"`
	Theirs bool      `json:"theirs"`
	By     string    `json:"by"`
	At     time.Time `json:"at"`
}

// FamilyPhone is a number parents see though a student of the same surname, or
// their parent, has it too.
type FamilyPhone struct {
	ID     int32          `json:"id"`
	Name   string         `json:"name"`
	Phone  string         `json:"phone"`
	Others []NumberHolder `json:"others"`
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

// SayPhone: the office says that one of the teacher's numbers is theirs,
// whoever else has it, or that it isn't.
func (d *Directory) SayPhone(ctx context.Context, offices scope.Offices, by string, teacher int32, phone string, theirs bool, today time.Time) error {
	c, err := d.cardOf(ctx, offices, teacher, today)
	if err != nil {
		return err
	}
	n, ok := NormalizePhone(phone)
	if !ok || !slices.Contains(c.numbers, n) {
		return ErrNotTheirNumber
	}
	return d.q.SayPhone(ctx, peopledb.SayPhoneParams{ID: teacher, Phone: text(&n), Theirs: pgtype.Bool{Bool: theirs, Valid: true}, ByName: text(&by)})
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
	return d.q.SayPhone(ctx, peopledb.SayPhoneParams{ID: teacher})
}

// holdersFor are who else has a number, with the names these branches may read.
func holdersFor(rows []peopledb.NumberHoldersRow, offices scope.Offices) []NumberHolder {
	out := []NumberHolder{}
	for _, h := range rows {
		o := NumberHolder{Kind: h.Kind}
		if offices.All || slices.ContainsFunc(h.Offices, func(id int32) bool { return slices.Contains(offices.List(), id) }) {
			name := strings.TrimSpace(h.Name)
			o.Name = &name
		}
		out = append(out, o)
	}
	return out
}

// FamilyPhones are the numbers shown because only the teacher's family has them
// too, of the given branches, by name: for the office to look at.
func (d *Directory) FamilyPhones(ctx context.Context, offices scope.Offices, today time.Time) ([]FamilyPhone, error) {
	cards, _, err := d.cardsOf(ctx, offices, today)
	if err != nil {
		return nil, err
	}
	out := []FamilyPhone{}
	for _, c := range cards {
		if c.Phone != "" && len(c.family) > 0 {
			out = append(out, FamilyPhone{ID: c.ID, Name: c.Name, Phone: c.Phone, Others: holdersFor(c.family, offices)})
		}
	}
	slices.SortFunc(out, func(a, b FamilyPhone) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// SaidPhones are the numbers the office said something of, of the given
// branches, by name.
func (d *Directory) SaidPhones(ctx context.Context, offices scope.Offices, today time.Time) ([]SaidPhone, error) {
	cards, _, err := d.cardsOf(ctx, offices, today)
	if err != nil {
		return nil, err
	}
	out := []SaidPhone{}
	for _, c := range cards {
		if c.said.Phone != "" {
			out = append(out, c.said)
		}
	}
	slices.SortFunc(out, func(a, b SaidPhone) int { return strings.Compare(a.Name, b.Name) })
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
		t := TeacherWithoutPhone{ID: id, Name: c.Name, Phone: c.raw, Groups: groups[id], Others: holdersFor(c.others, offices), Numbers: slices.Concat([]string{}, c.numbers)}
		switch {
		case c.refused:
			t.Kind = IssuePhoneRefused
		case len(c.others) > 0:
			t.Kind = IssuePhoneShared
		case strings.TrimSpace(c.raw) == "":
			t.Kind = IssuePhoneMissing
		default:
			t.Kind = IssuePhoneInvalid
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

package support

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/names"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
	"github.com/nazacd/makonbook-api/internal/support/supportdb"
)

// Support teachers HolliHop has no card for (spec 36.6): the office makes
// their account here, with a name, a phone and a branch, and they sign in
// with the phone as teachers do. Any support teacher can be switched off and
// on again: an account made here can't sign in while it is off, a HolliHop
// teacher only stops being a support teacher. When HolliHop has a card with
// an account's number, the sync joins them if the name is the same
// (people.JoinTeacher); otherwise someone decides here (SamePhone). Every
// change is in the support log, on the person's page.

const accountNameMax = 60

// The codes of a number that is someone's already (409).
const (
	CodePhoneHolliHop = "phone_hollihop_teacher" // a working HolliHop teacher's: choose them there
	CodePhoneSupport  = "phone_support_teacher"  // another account's made here
	CodePhoneOff      = "phone_switched_off"     // an account's that is switched off: switch it on
	CodePhoneTaken    = "phone_taken"            // a student's or a web account's
	CodeConfirm       = "support_confirm"        // switching off takes something away: confirm
	CodeOff           = "support_off"            // switched off (already, or first switch it on)
	CodeOn            = "support_on"             // on already
	CodeNotJoinable   = "support_not_joinable"
	// CodeAskManager (403): the other of two people with one number isn't
	// one this admin may decide about.
	CodeAskManager = "support_ask_manager"
)

// ErrAskManager: only someone with the support right for both people says
// whether they are one.
var ErrAskManager = errors.New("the other person isn't in your branches: ask a manager, who sees both, whether they are one person")

// PhoneError is a number that is someone's already.
type PhoneError struct {
	Code, Message string
	Teacher       *Person // who, when the admin may do something with them
}

func (e *PhoneError) Error() string { return e.Message }

// OffError asks to confirm what switching a support teacher off takes away.
type OffError struct{ Sessions, Waiting, Teachers int }

func (e *OffError) Error() string {
	return "They have lessons planned, requests waiting or teachers they serve: confirm to cancel and detach them."
}

// AccountInput is who an account made here is.
type AccountInput struct {
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Phone     string `json:"phone"`
}

func (in *AccountInput) check() error {
	for _, v := range []*string{&in.FirstName, &in.LastName} {
		// Without characters nobody sees (a zero-width space, a mark that
		// turns the writing around), pasted along.
		visible := strings.Map(func(r rune) rune {
			if unicode.In(r, unicode.Cf) || (unicode.IsControl(r) && !unicode.IsSpace(r)) {
				return -1
			}
			return r
		}, *v)
		s, err := trimmed(strings.Join(strings.Fields(visible), " "), accountNameMax, "a name")
		if err != nil {
			return err
		}
		if !names.HasLetter(s) {
			return &InputError{"give the first and the last name, in letters"}
		}
		*v = s
	}
	phone, ok := people.NormalizeMobile(in.Phone)
	if !ok {
		return &InputError{"the phone is a mobile number like +998 90 123 45 67"}
	}
	in.Phone = phone
	return nil
}

// NewAccountInput is an account and the support teacher's record.
type NewAccountInput struct {
	AccountInput
	TeacherInput
}

// Maker is the admin who writes an account's name and number: as in
// admin_access, so their rights can be looked at again.
type Maker struct {
	Name string
	Type string
	ID   int32
}

// Account is what the office keeps of someone made here.
type Account struct {
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Phone     string `json:"phone"`
	// OwnPassword: they have set one; until then the last 4 digits of the
	// phone sign them in, once.
	OwnPassword bool `json:"own_password"`
}

// LogEntry is one change the office (or the sync) made.
type LogEntry struct {
	At     time.Time       `json:"at"`
	By     string          `json:"by"`
	Action string          `json:"action"`
	Detail json.RawMessage `json:"detail"`
}

func (s *Service) logChange(ctx context.Context, q *supportdb.Queries, teacher int32, by, action string, detail map[string]any) error {
	if detail == nil {
		detail = map[string]any{}
	}
	raw, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	return q.Log(ctx, supportdb.LogParams{TeacherID: teacher, ByName: by, Action: action, Detail: raw})
}

// logOf is a support teacher's log, the latest first.
func (s *Service) logOf(ctx context.Context, q *supportdb.Queries, teacher int32) ([]LogEntry, error) {
	rows, err := q.LogOf(ctx, teacher)
	if err != nil {
		return nil, err
	}
	out := make([]LogEntry, len(rows))
	for i, r := range rows {
		out[i] = LogEntry{At: r.At.Time.UTC(), By: r.ByName, Action: r.Action, Detail: r.Detail}
	}
	return out, nil
}

// replan lays out the day's homework checks again after someone was
// attached, detached or joined.
func (s *Service) replan(ctx context.Context) {
	if s.plan == nil {
		return
	}
	if err := s.plan(ctx); err != nil {
		s.log.WarnContext(ctx, "support: plan the homework checks", "err", err)
	}
}

// mayChoose says whether the admin may make a HolliHop teacher a support
// teacher: one teaching in their branches, or no group at all.
func (s *Service) mayChoose(ctx context.Context, q *supportdb.Queries, sc scope.Offices, teacher int32) (bool, error) {
	if sc.All {
		return true, nil
	}
	taught, err := q.CandidateOffices(ctx, supportdb.CandidateOfficesParams{TeacherID: teacher, Today: s.today()})
	if err != nil {
		return false, err
	}
	mine := len(taught) == 0
	for _, o := range taught {
		mine = mine || sc.Has(o)
	}
	return mine, nil
}

// phoneFree refuses a number someone else has (self: the account it is for,
// 0 for a new one). It says who only if the admin may see that person.
func (s *Service) phoneFree(ctx context.Context, tx pgx.Tx, q *supportdb.Queries, sc scope.Offices, phone string, self int32) error {
	holders, err := people.PhoneHolders(ctx, tx, phone)
	if err != nil {
		return err
	}
	var off *PhoneError
	for _, h := range holders {
		if h.Kind == people.KindTeacher && h.ID == self {
			continue
		}
		if h.Kind == people.KindStudent {
			if h.Source == people.SourceSelf {
				e := &PhoneError{Code: CodePhoneTaken, Message: "This is the number of a web account someone made themselves. Use another number."}
				if sc.All { // web accounts have no branch
					e.Message = "This is the number of a web account: " + h.Name + ". Use another number."
				}
				return e
			}
			see := sc.All
			if !see {
				if see, err = q.StudentInOffices(ctx, supportdb.StudentInOfficesParams{StudentClientID: h.ID, OfficeIds: sc.List()}); err != nil {
					return err
				}
			}
			if see {
				return &PhoneError{Code: CodePhoneTaken, Message: "This is the number of a student: " + h.Name + ". Use another number."}
			}
			return &PhoneError{Code: CodePhoneTaken, Message: "This is the number of a student of another branch. Use another number."}
		}
		st, err := q.GetSupportTeacher(ctx, h.ID)
		support := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if h.Source == people.SourceOffice {
			e := &PhoneError{Code: CodePhoneSupport, Message: "This is the number of a support teacher of another branch."}
			if !h.Active {
				e = &PhoneError{Code: CodePhoneOff, Message: "This is the number of a support teacher's account that is switched off, in another branch."}
			}
			if support && sc.Has(st.OfficeID) {
				e.Teacher = &Person{h.ID, h.Name}
				e.Message = "This is " + h.Name + "'s number: a support teacher already."
				if !h.Active {
					e.Message = "This is " + h.Name + "'s number: a support teacher whose account is switched off. Switch it on instead."
				}
			}
			if !h.Active {
				off = e // another holder matters more
				continue
			}
			return e
		}
		e := &PhoneError{Code: CodePhoneHolliHop, Message: "This is a HolliHop teacher's number, from another branch: ask their branch's admin, or a manager."}
		if support {
			if sc.Has(st.OfficeID) {
				e.Teacher = &Person{h.ID, h.Name}
				e.Message = "This is " + h.Name + "'s number: a HolliHop teacher who is on the support teachers' list already."
			}
			return e
		}
		mine, err := s.mayChoose(ctx, q, sc, h.ID)
		if err != nil {
			return err
		}
		if mine {
			e.Teacher = &Person{h.ID, h.Name}
			e.Message = "HolliHop has a teacher with this number: " + h.Name + ". Choose them from HolliHop instead."
		}
		return e
	}
	if off != nil && self == 0 {
		return off
	}
	return nil
}

// CreateAccount makes a support teacher HolliHop has no card for. They sign
// in with the phone, the first time with its last 4 digits (spec 7).
func (s *Service) CreateAccount(ctx context.Context, sc scope.Offices, by Maker, in NewAccountInput) (AdminTeacherDetail, error) {
	if err := in.AccountInput.check(); err != nil {
		return AdminTeacherDetail{}, err
	}
	if err := in.TeacherInput.check(sc); err != nil {
		return AdminTeacherDetail{}, err
	}
	var id int32
	err := people.GiveNumbers(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		err := s.phoneFree(ctx, tx, q, sc, in.Phone, 0)
		if err != nil {
			return err
		}
		if id, err = people.CreateOfficeTeacher(ctx, tx, in.FirstName, in.LastName, in.Phone); err != nil {
			return err
		}
		if err := s.insertTeacher(ctx, q, id, by.Name, in.TeacherInput); err != nil {
			return err
		}
		if err := vouch(ctx, q, sc, by, id); err != nil {
			return err
		}
		return s.logChange(ctx, q, id, by.Name, "added", map[string]any{"made_here": true})
	})
	if err != nil {
		return AdminTeacherDetail{}, err
	}
	return s.Teacher(ctx, sc, id)
}

// ChangeAccount corrects the names and the phone of an account made here
// (HolliHop's are corrected in HolliHop). A new number signs them out
// everywhere; their password and linked accounts stay.
func (s *Service) ChangeAccount(ctx context.Context, sc scope.Offices, by Maker, teacher int32, in AccountInput) (AdminTeacherDetail, error) {
	if err := in.check(); err != nil {
		return AdminTeacherDetail{}, err
	}
	err := people.GiveNumbers(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		if _, err := s.adminTeacher(ctx, q, sc, teacher); err != nil {
			return err
		}
		was, err := people.LockOfficeTeacher(ctx, tx, teacher)
		if errors.Is(err, people.ErrNotFound) {
			return &InputError{"HolliHop's teachers are changed in HolliHop"}
		} else if err != nil {
			return err
		}
		fields, detail := []string{}, map[string]any{}
		if was.FirstName != in.FirstName || was.LastName != in.LastName {
			fields = append(fields, "name")
			detail["name_from"], detail["name_to"] = name(was.FirstName, was.LastName), name(in.FirstName, in.LastName)
		}
		if was.Phone != in.Phone {
			if err := s.phoneFree(ctx, tx, q, sc, in.Phone, teacher); err != nil {
				return err
			}
			fields = append(fields, "phone")
			detail["phone_from"], detail["phone_to"] = people.MaskPhone(was.Phone), people.MaskPhone(in.Phone)
			if err := auth.EndSessions(ctx, tx, people.KindTeacher, teacher); err != nil {
				return err
			}
			if err := q.SettlePairsOf(ctx, teacher); err != nil {
				return err
			}
		}
		if len(fields) == 0 {
			return nil
		}
		if err := people.ChangeOfficeTeacher(ctx, tx, people.OfficeTeacher{ID: teacher, FirstName: in.FirstName, LastName: in.LastName, Phone: in.Phone}); err != nil {
			return err
		}
		if err := vouch(ctx, q, sc, by, teacher); err != nil {
			return err
		}
		detail["fields"] = fields
		return s.logChange(ctx, q, teacher, by.Name, "changed", detail)
	})
	if err != nil {
		return AdminTeacherDetail{}, err
	}
	return s.Teacher(ctx, sc, teacher)
}

// vouch keeps whose word an account's name and number are: the admin who
// wrote them last, and their branches. The sync joins the account by itself to
// a card of another branch only within those they still have (people.mayJoin).
func vouch(ctx context.Context, q *supportdb.Queries, sc scope.Offices, by Maker, teacher int32) error {
	return q.Vouch(ctx, supportdb.VouchParams{TeacherID: teacher, MemberType: by.Type, MemberID: by.ID, Every: sc.All, OfficeIds: sc.List()})
}

// SwitchOff ends someone's support role: an account made here is signed out
// everywhere and can't sign in, a HolliHop teacher stays a teacher. Students
// no longer find them, the teachers they serve are detached (today's
// unfinished checks as when each is detached), their planned lessons and the
// requests waiting are cancelled and the students told. When there is any of
// that, it must be confirmed (OffError). The history stays.
func (s *Service) SwitchOff(ctx context.Context, sc scope.Offices, by string, teacher int32, confirm bool, reason string) (AdminTeacherDetail, error) {
	reason, err := trimmed(reason, reasonMax, "the reason")
	if err != nil {
		return AdminTeacherDetail{}, err
	}
	err = people.GiveNumbers(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		t, err := s.lockAccount(ctx, tx, q, sc, teacher)
		if err != nil {
			return err
		}
		if t.Ended {
			return &StateError{CodeOff, "They're switched off already."}
		}
		now := s.now()
		work, err := q.OpenWork(ctx, supportdb.OpenWorkParams{TeacherID: teacher, Now: ts(now)})
		if err != nil {
			return err
		}
		if !confirm && (work.Sessions > 0 || work.Waiting > 0 || work.Teachers > 0) {
			return &OffError{Sessions: int(work.Sessions), Waiting: int(work.Waiting), Teachers: int(work.Teachers)}
		}
		gone := " " + name(t.FirstName, t.LastName) + " no longer gives support lessons: you can ask another support teacher."
		why := "The support teacher no longer gives lessons."
		if reason != "" {
			gone += " " + reason
			why = reason
		}
		ids, err := q.ScheduledIDs(ctx, teacher)
		if err != nil {
			return err
		}
		for _, id := range ids {
			row, err := q.GetSession(ctx, id)
			if err != nil {
				return err
			}
			if !now.Before(row.StartsAt.Time) { // it was given, only never closed
				if err := q.SetSessionStatus(ctx, supportdb.SetSessionStatusParams{ID: id, Status: SessionDone}); err != nil {
					return err
				}
				if err := q.FinishBooked(ctx, id); err != nil {
					return err
				}
				continue
			}
			if err := q.SetSessionStatus(ctx, supportdb.SetSessionStatusParams{ID: id, Status: SessionCancelled, CancelReason: why}); err != nil {
				return err
			}
			booked, err := q.BookedIn(ctx, id)
			if err != nil {
				return err
			}
			for _, b := range booked {
				// The places a teacher booked can be taken along to their next
				// support teacher, in one step.
				how, then := supportdb.CancelRequestParams{ID: b.ID, CancelledBy: optText("admin"), CancelReason: why}, gone
				if b.BookingID.Valid {
					how.CancelDetail = optText(detailSession)
					then = " " + name(t.FirstName, t.LastName) + " no longer gives support lessons. Your teacher can choose another time: you'll get a message."
				}
				if err := q.CancelRequest(ctx, how); err != nil {
					return err
				}
				if err := s.notify(ctx, q, "student", b.StudentClientID, "Support lesson cancelled: "+row.TopicName,
					s.when(row.StartsAt.Time)+" is cancelled."+then); err != nil {
					return err
				}
			}
			if err := s.endBookings(ctx, q, row, byOffice, "the office", reason, name(t.FirstName, t.LastName)+" no longer gives support lessons. When you have a new "+
				"support teacher, you can choose another time for your students."); err != nil {
				return err
			}
		}
		waiting, err := q.WaitingRequests(ctx, teacher)
		if err != nil {
			return err
		}
		for _, w := range waiting {
			if err := q.CancelRequest(ctx, supportdb.CancelRequestParams{ID: w.ID, CancelledBy: optText("admin"), CancelReason: why}); err != nil {
				return err
			}
			if err := s.notify(ctx, q, "student", w.StudentClientID, "Support request cancelled: "+w.TopicName, strings.TrimSpace(gone)); err != nil {
				return err
			}
		}
		detached, err := q.DetachAll(ctx, teacher)
		if err != nil {
			return err
		}
		if err := q.EndRole(ctx, supportdb.EndRoleParams{TeacherID: teacher, EndedBy: optText(by)}); err != nil {
			return err
		}
		if t.MadeHere {
			if err := people.SwitchOfficeTeacher(ctx, tx, teacher, false); err != nil {
				return err
			}
			if err := auth.EndSessions(ctx, tx, people.KindTeacher, teacher); err != nil {
				return err
			}
		}
		detail := map[string]any{"sessions": work.Sessions, "waiting": work.Waiting}
		if len(detached) > 0 {
			detail["teachers"] = detached
		}
		if reason != "" {
			detail["reason"] = reason
		}
		return s.logChange(ctx, q, teacher, by, "off", detail)
	})
	if err != nil {
		return AdminTeacherDetail{}, err
	}
	s.replan(ctx)
	return s.Teacher(ctx, sc, teacher)
}

// lockAccount is lockTeacher for switching someone off or on, which writes
// to the row of an account made here: that row is locked for it at once.
// Taking the light lock first and this one later could wait for a save that
// has the light lock and waits for the support record.
func (s *Service) lockAccount(ctx context.Context, tx pgx.Tx, q *supportdb.Queries, sc scope.Offices, teacher int32) (supportdb.GetSupportTeacherRow, error) {
	if _, err := people.LockOfficeTeacher(ctx, tx, teacher); err != nil && !errors.Is(err, people.ErrNotFound) { // HolliHop's have none
		return supportdb.GetSupportTeacherRow{}, err
	}
	return s.lockTeacher(ctx, tx, q, sc, teacher)
}

// canSwitchOn: they are off and may be switched on, or are a joined support
// teacher the sync of an earlier image took for gone (a joined one stays
// while HolliHop doesn't say they are fired: spec 36.6).
func canSwitchOn(t supportdb.GetSupportTeacherRow) bool {
	return (t.Ended && (t.MadeHere || t.Employed)) || (t.Joined && !t.Fired && !t.Deleted && !t.Employed)
}

// SwitchOn gives the support role back. An account made here signs in again
// like anyone who returns: with the last 4 digits of the phone, once. So does
// a teacher joined from one whom the sync has let go meanwhile, because their
// card has no lessons.
func (s *Service) SwitchOn(ctx context.Context, sc scope.Offices, by string, teacher int32) (AdminTeacherDetail, error) {
	err := people.GiveNumbers(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		t, err := s.lockAccount(ctx, tx, q, sc, teacher)
		if err != nil {
			return err
		}
		switch {
		case canSwitchOn(t):
		case t.Employed:
			return &StateError{CodeOn, "They're on already."}
		case t.Deleted:
			return &StateError{CodeOff, "HolliHop no longer has their card, so it can't be switched on. If they work here again, add them as a new " +
				"support teacher, with the same phone; what they did before stays on this page."}
		case t.Fired:
			return &StateError{CodeOff, "They're fired in HolliHop. If they are back, correct it there first."}
		default:
			return &StateError{CodeOff, "They have no lessons in HolliHop now. When they have, switch them on."}
		}
		if !t.Employed {
			phone, ok := people.NormalizePhone(t.PhoneRaw)
			if ok {
				if err := s.phoneFree(ctx, tx, q, sc, phone, teacher); err != nil {
					return err
				}
			}
			if t.MadeHere {
				err = people.SwitchOfficeTeacher(ctx, tx, teacher, true)
			} else {
				err = people.ReactivateTeacher(ctx, tx, teacher, phone)
			}
			if err != nil {
				return err
			}
		}
		if err := q.BeginRole(ctx, teacher); err != nil {
			return err
		}
		return s.logChange(ctx, q, teacher, by, "on", nil)
	})
	if err != nil {
		return AdminTeacherDetail{}, err
	}
	s.replan(ctx) // someone the sync let go may serve teachers still
	return s.Teacher(ctx, sc, teacher)
}

// SamePhone is an account made here and a HolliHop person with one number,
// whom the sync didn't join by itself.
type SamePhone struct {
	ID          int64  `json:"id"`
	Account     Person `json:"account"`
	Office      Office `json:"office"`
	SwitchedOff bool   `json:"switched_off"` // the account is off: the number is HolliHop's person's
	Kind        string `json:"kind"`         // the HolliHop person: teacher or student
	// CanDecide: the admin has the support right for both people. Otherwise a
	// manager decides, and Phone, PersonID and Name are null.
	CanDecide bool      `json:"can_decide"`
	Phone     *string   `json:"phone"`
	PersonID  *int32    `json:"person_id"`
	Name      *string   `json:"name"`
	Reason    string    `json:"reason"`
	CanJoin   bool      `json:"can_join"`
	FoundAt   time.Time `json:"found_at"`
	// LeftBy decided they are two people; the number is still to correct.
	LeftBy *string    `json:"left_by"`
	LeftAt *time.Time `json:"left_at"`
}

// SamePhones lists the pairs of the admin's branches, those to decide first.
func (s *Service) SamePhones(ctx context.Context, sc scope.Offices) ([]SamePhone, error) {
	q := supportdb.New(s.pool)
	rows, err := q.SamePhone(ctx, supportdb.SamePhoneParams{AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return nil, err
	}
	out := make([]SamePhone, 0, len(rows))
	for _, r := range rows {
		p := SamePhone{ID: r.ID, Account: Person{r.AccountID, name(r.AccountFirst, r.AccountLast)}, Office: Office{r.OfficeID, r.OfficeName},
			SwitchedOff: r.SwitchedOff, Kind: r.PersonKind, Reason: r.Reason, FoundAt: r.FoundAt.Time.UTC(), LeftBy: textPtr(r.LeftBy)}
		if r.LeftAt.Valid {
			at := r.LeftAt.Time.UTC()
			p.LeftAt = &at
		}
		if p.CanDecide, err = s.mayDecide(ctx, s.pool, q, sc, r.PersonKind, r.PersonID); err != nil {
			return nil, err
		}
		if p.CanDecide {
			phone, id, n := r.PhoneRaw, r.PersonID, name(r.FirstName, r.LastName)
			p.Phone, p.PersonID, p.Name = &phone, &id, &n
			p.CanJoin = r.PersonKind == people.KindTeacher && r.Reason != people.JoinShared
		}
		out = append(out, p)
	}
	return out, nil
}

// mayDecide: the admin has the support right for the HolliHop person too. A
// teacher teaches in one of their branches (now, or within two weeks) and, as
// a support teacher already, is of their branches; a student is of their
// branches. A teacher with no lesson now is anyone's to choose from HolliHop
// (mayChoose), but not to join or to call someone else: which branch they
// belong to isn't certain between two terms, and joining can't be undone, so
// only someone who sees every branch decides.
func (s *Service) mayDecide(ctx context.Context, db people.DB, q *supportdb.Queries, sc scope.Offices, kind string, id int32) (bool, error) {
	if sc.All {
		return true, nil
	}
	if kind == people.KindStudent {
		return q.StudentInOffices(ctx, supportdb.StudentInOfficesParams{StudentClientID: id, OfficeIds: sc.List()})
	}
	st, err := q.GetSupportTeacher(ctx, id)
	if err == nil && !sc.Has(st.OfficeID) {
		return false, nil
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	teaches, err := people.TeachingOffices(ctx, db, id, s.today().Time)
	return slices.ContainsFunc(teaches, sc.Has), err
}

// samePhonePair reads a pair to decide about, inside the transaction that
// does: the account is of the admin's branches (ErrNotFound otherwise), and so
// is the other (ErrAskManager).
func (s *Service) samePhonePair(ctx context.Context, tx pgx.Tx, q *supportdb.Queries, sc scope.Offices, id int64) (supportdb.SamePhonePairRow, error) {
	r, err := q.SamePhonePair(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !sc.Has(r.OfficeID)) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	ok, err := s.mayDecide(ctx, tx, q, sc, r.PersonKind, r.PersonID)
	if err == nil && !ok {
		err = ErrAskManager
	}
	return r, err
}

// Join makes an account made here the HolliHop teacher with its number, as
// the admin says they are one person. It answers the teacher's id: the
// account's page is theirs from then on.
func (s *Service) Join(ctx context.Context, sc scope.Offices, by string, id int64) (int32, error) {
	var teacher int32
	err := people.GiveNumbers(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		r, err := s.samePhonePair(ctx, tx, q, sc, id)
		if err != nil {
			return err
		}
		if r.PersonKind != people.KindTeacher {
			return &StateError{CodeNotJoinable, "A student's number: correct it on one side."}
		}
		teacher = r.PersonID
		_, err = people.JoinByHand(ctx, tx, r.AccountID, r.PersonID, by)
		if errors.Is(err, people.ErrNotJoinable) {
			return &StateError{CodeNotJoinable, "They can't be joined as they are now: the teacher must work in HolliHop and be the only one there with this number. " +
				"What HolliHop says is read every 15 minutes."}
		}
		return err
	})
	if err != nil {
		return 0, err
	}
	s.replan(ctx)
	return teacher, nil
}

// LeaveApart records that the two are different people: they are never
// joined by the sync, and the number is corrected on one side.
func (s *Service) LeaveApart(ctx context.Context, sc scope.Offices, by string, id int64) ([]SamePhone, error) {
	err := people.GiveNumbers(ctx, s.pool, func(tx pgx.Tx) error {
		q := supportdb.New(tx)
		r, err := s.samePhonePair(ctx, tx, q, sc, id)
		if err != nil {
			return err
		}
		n, err := q.LeaveApart(ctx, supportdb.LeaveApartParams{ID: id, LeftBy: optText(by)})
		if err != nil || n == 0 {
			return err
		}
		return s.logChange(ctx, q, r.AccountID, by, "left_apart", map[string]any{"kind": r.PersonKind, "person_id": r.PersonID})
	})
	if err != nil {
		return nil, err
	}
	return s.SamePhones(ctx, sc)
}

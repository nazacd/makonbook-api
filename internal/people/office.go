package people

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/people/peopledb"
	"github.com/nazacd/makonbook-api/internal/platform/names"
	"github.com/nazacd/makonbook-api/internal/platform/postgres"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
)

// Support teachers' accounts the office makes in the panel for people
// HolliHop has no card for (spec 36.6): rows of teachers with source
// 'office' and ids of their own. The support feature decides who may; here
// are the rows, who has a number, and the sync's join (joinOfficeAccounts).

// DB is the database, or a transaction, for the reads above and below.
type DB = peopledb.DBTX

// phonesLock is the advisory lock of whoever gives out numbers.
const phonesLock int64 = 0x4d616b50686f6e65 // "MakPhone"

// LockPhones makes the caller's transaction the only one that gives numbers
// out (accounts made, changed, switched on or joined, and the sync's run),
// until it ends. A sync's transaction takes some seconds: wait for it.
func LockPhones(ctx context.Context, tx pgx.Tx) error {
	return peopledb.New(tx).LockPhones(ctx, phonesLock)
}

// How long GiveNumbers waits for a sync's transaction (a few seconds in a full
// run), and how often it looks.
const (
	numbersWait  = 5 * time.Second
	numbersEvery = 100 * time.Millisecond
)

var errNumbersHeld = errors.New("the numbers are being given out")

// GiveNumbers runs fn in a transaction that is the only one to give numbers
// out (LockPhones), for a request: it never waits for the lock with a
// connection in its hand, because a few such requests would hold every
// connection the API has while a sync runs, and everyone else would wait. It
// tries, gives the connection back and tries again; after numbersWait it is
// postgres.ErrBusy. fn may run more than once (postgres.InTx).
func GiveNumbers(ctx context.Context, db postgres.Beginner, fn func(tx pgx.Tx) error) error {
	for until := time.Now().Add(numbersWait); ; {
		err := postgres.InTx(ctx, db, func(tx pgx.Tx) error {
			if ok, err := peopledb.New(tx).TryLockPhones(ctx, phonesLock); err != nil {
				return err
			} else if !ok {
				return errNumbersHeld
			}
			return fn(tx)
		})
		if !errors.Is(err, errNumbersHeld) {
			return err
		}
		if time.Now().After(until) {
			return postgres.ErrBusy
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(numbersEvery):
		}
	}
}

// lastOfficeID: the office's accounts have this id and those below.
const lastOfficeID = -1000001

// HoldTeacher keeps a teacher from being joined to another id until the
// caller's transaction ends, so what it writes for them isn't lost: it is
// written first, and moved by the join, or it waits for a join in progress
// and is written for the HolliHop teacher they are now. It answers the id to
// write to, and comes before any other lock the transaction takes on their
// rows: the teacher's row first, then the support record, then what hangs on
// it, is the order JoinTeacher takes them in too, so neither can lock the
// other. Of two teachers the smaller id comes first. Only the office's
// accounts are ever joined away (spec 36.6), but the card's row is held as
// well: the join changes both.
func HoldTeacher(ctx context.Context, tx pgx.Tx, id int32) (int32, error) {
	q := peopledb.New(tx)
	held, err := q.HoldTeacher(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) && id <= lastOfficeID {
		held, err = q.JoinedInto(ctx, strconv.Itoa(int(id)))
	}
	if err != nil {
		return 0, notFound(err)
	}
	return held, nil
}

// CurrentTeacher is the id a teacher has now (see HoldTeacher), without
// holding them.
func CurrentTeacher(ctx context.Context, db peopledb.DBTX, id int32) (int32, error) {
	p, err := NewDirectory(db).Get(ctx, KindTeacher, id)
	return p.ID, err
}

// ReactivateTeacher lets a HolliHop teacher who isn't fired sign in again
// though they have no lessons there: a support teacher who came from an
// account the office made (the sync keeps them, JoinedSupportTeachers). phone
// is E.164, "" for none; the caller holds LockPhones.
func ReactivateTeacher(ctx context.Context, tx pgx.Tx, id int32, phone string) error {
	return peopledb.New(tx).ReactivateTeacher(ctx, peopledb.ReactivateTeacherParams{ID: id, Phone: text(phoneOrNil(phone))})
}

func phoneOrNil(phone string) *string {
	if phone == "" {
		return nil
	}
	return &phone
}

// Holder is someone who has a number.
type Holder struct {
	PersonKey
	Name      string // HolliHop's, or the account's
	Source    string
	Active    bool    // false only for an office account that is switched off
	OfficeIDs []int32 // a student's branches in HolliHop
}

// PhoneHolders is everyone active whose number, however it is written, is
// phone (E.164): students and teachers, web accounts, the office's accounts
// (also those switched off).
func PhoneHolders(ctx context.Context, db peopledb.DBTX, phone string) ([]Holder, error) {
	rows, err := peopledb.New(db).ListPhoneHolders(ctx)
	if err != nil {
		return nil, fmt.Errorf("who has the number: %w", err)
	}
	var out []Holder
	for _, r := range rows {
		if r.LoginPhone != phone {
			if e164, ok := NormalizePhone(r.PhoneRaw); !ok || e164 != phone {
				continue
			}
		}
		out = append(out, Holder{PersonKey: PersonKey{r.PersonKind, r.PersonID}, Name: strings.TrimSpace(r.FirstName + " " + r.LastName),
			Source: r.Source, Active: r.Active, OfficeIDs: r.OfficeIds})
	}
	return out, nil
}

// OfficeTeacher is an account the office made.
type OfficeTeacher struct {
	ID                  int32
	FirstName, LastName string
	Phone               string // E.164
	Active              bool
}

// CreateOfficeTeacher makes an account that signs in with phone (E.164) from
// now on. The caller holds LockPhones and saw that nobody has the number.
func CreateOfficeTeacher(ctx context.Context, tx pgx.Tx, firstName, lastName, phone string) (int32, error) {
	id, err := peopledb.New(tx).InsertOfficeTeacher(ctx, peopledb.InsertOfficeTeacherParams{FirstName: firstName, LastName: lastName, Phone: phone})
	if err != nil {
		return 0, fmt.Errorf("make the account: %w", err)
	}
	return id, nil
}

// LockOfficeTeacher reads an account the office made, to change it in the
// caller's transaction. ErrNotFound for a HolliHop teacher.
func LockOfficeTeacher(ctx context.Context, tx pgx.Tx, id int32) (OfficeTeacher, error) {
	r, err := peopledb.New(tx).LockOfficeTeacher(ctx, id)
	if err != nil {
		return OfficeTeacher{}, notFound(err)
	}
	return OfficeTeacher{ID: r.ID, FirstName: r.FirstName, LastName: r.LastName, Phone: r.PhoneRaw, Active: r.Active}, nil
}

// ChangeOfficeTeacher corrects an account's names and number (the caller
// holds LockPhones).
func ChangeOfficeTeacher(ctx context.Context, tx pgx.Tx, t OfficeTeacher) error {
	return peopledb.New(tx).ChangeOfficeTeacher(ctx, peopledb.ChangeOfficeTeacherParams{ID: t.ID, FirstName: t.FirstName, LastName: t.LastName, Phone: t.Phone})
}

// SwitchOfficeTeacher switches an account off (nobody signs in to it, and its
// number is free) or on again: a new active period, on the default password,
// as for anyone who returns (the caller holds LockPhones).
func SwitchOfficeTeacher(ctx context.Context, tx pgx.Tx, id int32, on bool) error {
	if on {
		return peopledb.New(tx).SwitchOnOfficeTeacher(ctx, id)
	}
	return peopledb.New(tx).SwitchOffOfficeTeacher(ctx, id)
}

// JoinByHand joins an office account to a HolliHop teacher with its number,
// as someone decided in the panel: JoinTeacher, and the number signs the
// teacher in at once rather than after the next sync. ErrNotJoinable unless
// the teacher works and is the only one in HolliHop with the number.
func JoinByHand(ctx context.Context, tx pgx.Tx, account, teacher int32, by string) (Join, error) {
	a, err := LockOfficeTeacher(ctx, tx, account)
	if errors.Is(err, ErrNotFound) {
		return Join{}, ErrNotJoinable
	} else if err != nil {
		return Join{}, err
	}
	holders, err := PhoneHolders(ctx, tx, a.Phone)
	if err != nil {
		return Join{}, err
	}
	found := false
	for _, h := range holders {
		switch {
		case h.Source == SourceOffice:
		case h.Kind == KindTeacher && h.ID == teacher:
			found = true
		default:
			return Join{}, ErrNotJoinable
		}
	}
	if !found {
		return Join{}, ErrNotJoinable
	}
	j, err := JoinTeacher(ctx, tx, account, teacher, by)
	if err != nil {
		return Join{}, err
	}
	if err := peopledb.New(tx).SetTeacherLoginPhones(ctx, peopledb.SetTeacherLoginPhonesParams{Ids: []int32{teacher}, Phones: []string{a.Phone}}); err != nil {
		return Join{}, fmt.Errorf("give login phone: %w", err)
	}
	return j, nil
}

// JoinFailure is a pair the sync couldn't join; it is shown in the panel.
type JoinFailure struct {
	AccountID int32  `json:"account_id"`
	TeacherID int32  `json:"teacher_id"`
	Error     string `json:"error"`
}

// Reasons of a pair the sync left for a person (support_joins.reason).
const (
	JoinOtherName = "name"    // the number is a teacher's with another name
	JoinBranch    = "branch"  // the same name, but the card isn't in the account's branch (mayJoin)
	JoinStudent   = "student" // a student's
	JoinShared    = "shared"  // several people's in HolliHop
	JoinFailed    = "failed"  // joining them went wrong
)

// joinOfficeAccounts handles the office's accounts (spec 36.6) whose number
// HolliHop has now, on a card new in this run or on one stored before whose
// number was changed: when it is one working teacher's with exactly the same
// first name and surname (names.Same), in a branch the account's maker may
// speak for (mayJoin), the account is joined to the card (JoinTeacher). Otherwise the
// account keeps the number, the HolliHop person gets none and an issue, and
// the pair is shown in the panel for someone to decide; a pair someone left
// apart is never joined here. A switched-off account holds no number: it is
// joined, so its history comes back with the person, or shown.
//
// One pair that can't be joined never stops the run: its savepoint is rolled
// back and the pair is shown.
func joinOfficeAccounts(ctx context.Context, tx pgx.Tx, q *peopledb.Queries, plan *loginPlan, s Snapshot, res *Result) error {
	accounts, err := q.OfficeTeachers(ctx)
	if err != nil {
		return fmt.Errorf("the office's accounts: %w", err)
	}
	apart := map[[2]int32]bool{}
	if len(accounts) > 0 {
		rows, err := q.LeftApart(ctx)
		if err != nil {
			return fmt.Errorf("accounts left apart: %w", err)
		}
		for _, r := range rows {
			if r.PersonKind == KindTeacher {
				apart[[2]int32{r.AccountID, r.PersonID}] = true
			}
		}
	}
	open := peopledb.SettleSupportJoinsParams{AccountIds: []int32{}, PersonKinds: []string{}, PersonIds: []int32{}}
	for _, a := range accounts {
		phone, ok := NormalizePhone(a.PhoneRaw)
		if !ok {
			continue
		}
		holders := plan.holders[phone]
		if len(holders) == 0 {
			continue
		}
		reason := JoinOtherName
		one := holders[0]
		switch {
		case len(holders) > 1:
			reason = JoinShared
		case one.Kind == KindStudent:
			reason = JoinStudent
		case names.Same(names.Name{First: a.FirstName, Last: a.LastName}, names.Name{First: one.FirstName, Last: one.LastName}) && !apart[[2]int32{a.ID, one.ID}]:
			may, err := mayJoin(ctx, q, a, one.ID, s)
			if err != nil {
				return err
			}
			if !may {
				reason = JoinBranch
				break
			}
			joined, err := tryJoin(ctx, tx, a.ID, one.ID)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err == nil {
				res.JoinedTeachers = append(res.JoinedTeachers, joined)
				continue
			}
			reason = JoinFailed
			res.JoinsFailed = append(res.JoinsFailed, JoinFailure{AccountID: a.ID, TeacherID: one.ID, Error: err.Error()})
		}
		if !a.Active && (reason == JoinStudent || reason == JoinShared) {
			continue // the number isn't theirs any more
		}
		for _, h := range holders {
			if err := q.UpsertSupportJoin(ctx, peopledb.UpsertSupportJoinParams{AccountID: a.ID, PersonKind: h.Kind, PersonID: h.ID, Reason: reason}); err != nil {
				return fmt.Errorf("account %d has a HolliHop number: %w", a.ID, err)
			}
			open.AccountIds = append(open.AccountIds, a.ID)
			open.PersonKinds = append(open.PersonKinds, h.Kind)
			open.PersonIds = append(open.PersonIds, h.ID)
			key := PersonKey{h.Kind, h.ID}
			if _, has := plan.login[key]; !a.Active || !has {
				continue
			}
			delete(plan.login, key)
			plan.issues = append(plan.issues, Issue{Person: key, Kind: IssueSupportAccount, Detail: fmt.Sprintf(
				"mobile %s is the number of a support teacher's account added in the panel (branch %s); ask a manager, who says in Support, "+
					"Teachers, Same phone whether they are one person; if they aren't, correct the number in HolliHop", phone, a.Office)})
		}
	}
	if err := q.SettleSupportJoins(ctx, open); err != nil {
		return fmt.Errorf("settle the pairs with one number: %w", err)
	}
	sortIssues(plan.issues)
	return nil
}

// mayJoin: the sync joins an account to a card by itself only when whoever
// made it could speak for that teacher, since nobody is asked: the card
// teaches in the account's own branch (now or within TeacherLeadDays), or
// the one who last wrote the account's name and number has the support right
// in every branch the card teaches in, then and still. A card that is a support teacher
// already must be so in one of those branches too. Otherwise someone with
// the right for both decides, so an account made with another branch's
// teacher's name and number is never theirs by itself.
func mayJoin(ctx context.Context, q *peopledb.Queries, a peopledb.OfficeTeachersRow, card int32, s Snapshot) (bool, error) {
	// The maker's word is good where it was then and is now: someone who left
	// the panel, or lost a branch, no longer speaks for it.
	var now scope.Offices
	if s.SupportRights != nil && a.VouchedType != "" {
		var err error
		if now, err = s.SupportRights(ctx, a.VouchedType, a.VouchedID); err != nil {
			return false, fmt.Errorf("the rights of who made account %d: %w", a.ID, err)
		}
	}
	vouched := func(office int32) bool {
		return now.Has(office) && (a.VouchedAll || slices.Contains(a.VouchedOffices, office))
	}
	support, err := q.SupportOfficeOf(ctx, card)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, fmt.Errorf("the card's support branch: %w", err)
	}
	if err == nil && support != a.OfficeID && !vouched(support) {
		return false, nil
	}
	teaches, err := teachingOffices(ctx, q, card, s.Today)
	if err != nil {
		return false, err
	}
	if slices.Contains(teaches, a.OfficeID) || (a.VouchedAll && now.All) {
		return true, nil
	}
	return len(teaches) > 0 && !slices.ContainsFunc(teaches, func(o int32) bool { return !vouched(o) }), nil
}

// TeachingOffices are the branches a teacher has lessons in: now, or from a
// day within TeacherLeadDays. None for a teacher between lessons: HolliHop's
// schedule, which each sync stores anew, doesn't say for certain where they
// belonged before.
func TeachingOffices(ctx context.Context, db peopledb.DBTX, teacher int32, today time.Time) ([]int32, error) {
	return teachingOffices(ctx, peopledb.New(db), teacher, today)
}

func teachingOffices(ctx context.Context, q *peopledb.Queries, teacher int32, today time.Time) ([]int32, error) {
	out, err := q.CardOffices(ctx, peopledb.CardOfficesParams{TeacherID: teacher, Today: date(today), Soon: date(today.AddDate(0, 0, TeacherLeadDays))})
	if err != nil {
		return nil, fmt.Errorf("the branches of teacher %d: %w", teacher, err)
	}
	return out, nil
}

// tryJoin joins in a savepoint, so a failure leaves the run as it was.
func tryJoin(ctx context.Context, tx pgx.Tx, account, teacher int32) (Join, error) {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return Join{}, err
	}
	j, err := JoinTeacher(ctx, sp, account, teacher, SyncName)
	if err != nil {
		_ = sp.Rollback(context.WithoutCancel(ctx))
		return Join{}, err
	}
	return j, sp.Commit(ctx)
}

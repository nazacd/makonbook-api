// Package staff is the school's employees (spec 44): everyone who works at
// SAT MAKON, from the office's staff list, with their photo, position and
// branch, for the Employees page of the admin panel. A row is joined to the
// person HolliHop or the panel knows (a teacher, an employee, a SATMAKON
// account), so that person finds their photo and details in the panel's
// profile; a teacher's photo is their portrait (spec 37.10).
package staff

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/hollihop"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/names"
	"github.com/nazacd/makonbook-api/internal/platform/postgres"
	"github.com/nazacd/makonbook-api/internal/satresults"
	db "github.com/nazacd/makonbook-api/internal/staff/staffdb"
)

var (
	ErrNotFound    = errors.New("staff: not found")
	ErrUnavailable = errors.New("HolliHop isn't answering now: try again in a minute")
)

// InputError is a request the admin panel shouldn't have sent.
type InputError struct{ Message string }

func (e *InputError) Error() string { return e.Message }

// LinkedError: the person is joined to another employee already.
type LinkedError struct{ Message string }

func (e *LinkedError) Error() string { return e.Message }

// HolliHop is what the employees need of it: its employees, to join the
// list to them.
type HolliHop interface {
	GetEmployee(ctx context.Context, id int32) (e hollihop.Employee, ok bool, err error)
	FindEmployees(ctx context.Context, term string) ([]hollihop.Employee, error)
}

// Portraits keeps the teachers' portraits (satresults).
type Portraits interface {
	SetPortrait(ctx context.Context, teacher int32, data []byte) (int32, error)
	RemovePortrait(ctx context.Context, teacher int32) error
}

type Service struct {
	pool      *pgxpool.Pool
	hh        HolliHop // nil without HolliHop
	portraits Portraits
}

func NewService(pool *pgxpool.Pool, hh HolliHop, portraits Portraits) *Service {
	return &Service{pool: pool, hh: hh, portraits: portraits}
}

// Office is a branch.
type Office struct {
	ID   int32  `json:"id"`
	Name string `json:"name"`
}

// Linked is the person an employee is joined to.
type Linked struct {
	ID       int32  `json:"id"`
	Name     string `json:"name"`
	Position string `json:"position,omitempty"` // a HolliHop employee's
	Fired    bool   `json:"fired,omitempty"`    // a HolliHop teacher who no longer teaches here
	// Office: a teacher who is an account made in the panel (spec 36.6), not
	// a HolliHop card.
	Office bool `json:"office,omitempty"`
	// Telegram is the username a teacher gave for parents (spec 12.7).
	Telegram *Telegram `json:"telegram,omitempty"`
}

// Telegram is a username parents see once the teacher has confirmed it.
type Telegram struct {
	Username  string `json:"username"`
	Confirmed bool   `json:"confirmed"`
}

// TeacherTelegram is a teacher with theirs.
type TeacherTelegram struct {
	TeacherID int32  `json:"teacher_id"`
	Name      string `json:"name"`
	Telegram
}

// Employee is one of the school's people.
type Employee struct {
	ID         int32  `json:"id"`
	Name       string `json:"name"`
	OfficeID   *int32 `json:"office_id"`
	OfficeName string `json:"office_name"`
	// Position is as the list or the office has it; HolliHop's, where they
	// are a HolliHop employee, is with that link.
	Position string  `json:"position"`
	Phone    string  `json:"phone"`
	Note     string  `json:"note"`
	ListRow  *int32  `json:"list_row"`
	Teacher  *Linked `json:"teacher"`
	HolliHop *Linked `json:"hollihop_employee"`
	Account  *Linked `json:"account"`
	PhotoURL *string `json:"photo_url"`
	// Portrait: the photo is their teacher portrait (spec 37.10), the one
	// the results board and the app show.
	Portrait  bool       `json:"portrait"`
	LeftAt    *time.Time `json:"left_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	UpdatedBy string     `json:"updated_by"`
}

// Listing is the Employees page.
type Listing struct {
	Employees []Employee `json:"employees"`
	Offices   []Office   `json:"offices"`
	// Telegrams: every teacher who gave a Telegram username, on the list or not.
	Telegrams []TeacherTelegram `json:"telegrams"`
}

// photoPath is where the panel reads a photo.
const photoPath = "/v1/admin/photos/"

// PhotoURL is where the panel shows a photo.
func PhotoURL(id string) *string {
	if id == "" {
		return nil
	}
	u := photoPath + id
	return &u
}

func employee(r db.ListStaffRow) Employee {
	e := Employee{ID: r.ID, Name: r.Name, OfficeName: r.OfficeName, Position: r.Position, Phone: r.Phone, Note: r.Note,
		PhotoURL: PhotoURL(r.PhotoID), Portrait: r.Portrait, UpdatedAt: r.UpdatedAt.Time.UTC(), UpdatedBy: r.UpdatedBy}
	if r.OfficeID.Valid {
		e.OfficeID = &r.OfficeID.Int32
	}
	if r.ListRow.Valid {
		e.ListRow = &r.ListRow.Int32
	}
	if r.TeacherID.Valid {
		e.Teacher = &Linked{ID: r.TeacherID.Int32, Name: oneSpace(r.TeacherName), Fired: r.TeacherFired, Office: r.TeacherOffice}
		if r.TelegramUsername != "" {
			e.Teacher.Telegram = &Telegram{r.TelegramUsername, r.TelegramConfirmed}
		}
	}
	if r.EmployeeID.Valid {
		e.HolliHop = &Linked{ID: r.EmployeeID.Int32, Name: r.EmployeeName, Position: r.EmployeePosition}
	}
	if r.AccountID.Valid {
		e.Account = &Linked{ID: r.AccountID.Int32, Name: r.AccountName}
	}
	if r.LeftAt.Valid {
		t := r.LeftAt.Time.UTC()
		e.LeftAt = &t
	}
	return e
}

// List is everyone, those who left last.
func (s *Service) List(ctx context.Context) (Listing, error) {
	q := db.New(s.pool)
	rows, err := q.ListStaff(ctx, pgtype.Int4{})
	if err != nil {
		return Listing{}, err
	}
	out := Listing{Employees: make([]Employee, 0, len(rows)), Offices: []Office{}, Telegrams: []TeacherTelegram{}}
	for _, r := range rows {
		out.Employees = append(out.Employees, employee(r))
	}
	offices, err := q.Offices(ctx)
	if err != nil {
		return Listing{}, err
	}
	for _, o := range offices {
		out.Offices = append(out.Offices, Office{o.ID, o.Name})
	}
	telegrams, err := q.Telegrams(ctx)
	if err != nil {
		return Listing{}, err
	}
	for _, t := range telegrams {
		out.Telegrams = append(out.Telegrams, TeacherTelegram{t.ID, oneSpace(t.Name), Telegram{t.TelegramUsername, t.TelegramConfirmed}})
	}
	return out, nil
}

// RemoveTelegram takes away the username a teacher gave for parents: it isn't
// theirs, or they asked. They can give another.
func (s *Service) RemoveTelegram(ctx context.Context, by string, teacher int32) error {
	n, err := db.New(s.pool).RemoveTelegram(ctx, teacher)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	slog.InfoContext(ctx, "staff: a teacher's Telegram username removed", "teacher", teacher, "by", by)
	return nil
}

// Get is one employee.
func (s *Service) Get(ctx context.Context, id int32) (Employee, error) {
	return get(ctx, db.New(s.pool), id)
}

func get(ctx context.Context, q *db.Queries, id int32) (Employee, error) {
	rows, err := q.ListStaff(ctx, pgtype.Int4{Int32: id, Valid: true})
	if err != nil {
		return Employee{}, err
	}
	if len(rows) == 0 {
		return Employee{}, ErrNotFound
	}
	return employee(rows[0]), nil
}

// Input is an employee as the panel sends it.
type Input struct {
	Name       string `json:"name"`
	OfficeID   *int32 `json:"office_id"`
	Position   string `json:"position"`
	Phone      string `json:"phone"`
	Note       string `json:"note"`
	TeacherID  *int32 `json:"teacher_id"`
	EmployeeID *int32 `json:"employee_id"` // HolliHop's
	AccountID  *int32 `json:"account_id"`
	Left       bool   `json:"left"`
}

const (
	maxName     = 120
	maxPosition = 80
	maxNote     = 500
)

func (in *Input) check() error {
	in.Name = oneSpace(visible(in.Name))
	in.Position = oneSpace(visible(in.Position))
	in.Note = strings.TrimSpace(visible(in.Note))
	switch {
	case !names.HasLetter(in.Name):
		return &InputError{"give the name, in letters"}
	case len([]rune(in.Name)) > maxName:
		return &InputError{fmt.Sprintf("the name is at most %d characters", maxName)}
	case len([]rune(in.Position)) > maxPosition:
		return &InputError{fmt.Sprintf("the position is at most %d characters", maxPosition)}
	case len([]rune(in.Note)) > maxNote:
		return &InputError{fmt.Sprintf("the note is at most %d characters", maxNote)}
	}
	if in.Phone = strings.TrimSpace(in.Phone); in.Phone != "" {
		p, ok := people.NormalizePhone(in.Phone)
		if !ok {
			return &InputError{"the phone is a number like +998 90 123 45 67"}
		}
		in.Phone = p
	}
	for _, id := range []*int32{in.OfficeID, in.TeacherID, in.EmployeeID, in.AccountID} {
		if id != nil && *id == 0 {
			return &InputError{"no such id"}
		}
	}
	return nil
}

// Create adds an employee.
func (s *Service) Create(ctx context.Context, by string, in Input) (Employee, error) {
	if err := in.check(); err != nil {
		return Employee{}, err
	}
	emp, err := s.hollihopEmployee(ctx, in.EmployeeID, nil)
	if err != nil {
		return Employee{}, err
	}
	var id int32
	err = postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		var err error
		id, err = q.InsertStaff(ctx, db.InsertStaffParams{Name: in.Name, OfficeID: int4(in.OfficeID), Position: in.Position,
			Phone: in.Phone, Note: in.Note, TeacherID: int4(in.TeacherID), EmployeeID: int4(in.EmployeeID), AccountID: int4(in.AccountID),
			EmployeeName: emp.name, EmployeePosition: emp.position, LeftAt: leftAt(in.Left), UpdatedBy: by})
		return taken(err)
	})
	if err != nil {
		return Employee{}, err
	}
	return s.Get(ctx, id)
}

// Update changes an employee. A teacher they are joined to now who has no
// portrait takes their photo as it.
func (s *Service) Update(ctx context.Context, by string, id int32, in Input) (Employee, error) {
	if err := in.check(); err != nil {
		return Employee{}, err
	}
	cur, err := s.Get(ctx, id)
	if err != nil {
		return Employee{}, err
	}
	emp, err := s.hollihopEmployee(ctx, in.EmployeeID, cur.HolliHop)
	if err != nil {
		return Employee{}, err
	}
	err = postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		row, err := q.LockStaff(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		_, err = q.UpdateStaff(ctx, db.UpdateStaffParams{ID: id, Name: in.Name, OfficeID: int4(in.OfficeID), Position: in.Position,
			Phone: in.Phone, Note: in.Note, TeacherID: int4(in.TeacherID), EmployeeID: int4(in.EmployeeID), AccountID: int4(in.AccountID),
			EmployeeName: emp.name, EmployeePosition: emp.position, Gone: in.Left, UpdatedBy: by})
		if err := taken(err); err != nil {
			return err
		}
		if in.TeacherID != nil && row.PhotoID.Valid {
			return givePortrait(ctx, q, *in.TeacherID, row.PhotoID.String, by, id)
		}
		return nil
	})
	if err != nil {
		return Employee{}, err
	}
	return s.Get(ctx, id)
}

// givePortrait makes an employee's own photo the portrait of the teacher
// they are joined to, when that teacher has none.
func givePortrait(ctx context.Context, q *db.Queries, teacher int32, photo, by string, id int32) error {
	n, err := q.GivePortrait(ctx, db.GivePortraitParams{TeacherID: teacher, PhotoID: photo})
	if err != nil || n == 0 {
		return err
	}
	return q.SetStaffPhoto(ctx, db.SetStaffPhotoParams{ID: id, UpdatedBy: by})
}

type hhEmployee struct{ name, position string }

// hollihopEmployee is the HolliHop employee's name and position: asked of
// HolliHop when they are newly joined, else kept.
func (s *Service) hollihopEmployee(ctx context.Context, id *int32, cur *Linked) (hhEmployee, error) {
	switch {
	case id == nil:
		return hhEmployee{}, nil
	case cur != nil && cur.ID == *id:
		return hhEmployee{cur.Name, cur.Position}, nil
	case s.hh == nil:
		return hhEmployee{}, ErrUnavailable
	}
	e, ok, err := s.hh.GetEmployee(ctx, *id)
	if err != nil {
		return hhEmployee{}, fmt.Errorf("%w (%w)", ErrUnavailable, err)
	}
	if !ok {
		return hhEmployee{}, &InputError{"HolliHop has no such employee"}
	}
	return hhEmployee{oneSpace(e.FirstName + " " + e.LastName), oneSpace(e.Position)}, nil
}

// taken turns a write's errors into what the panel says.
func taken(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return err
	}
	switch pg.Code {
	case "23505": // unique
		what := map[string]string{"staff_teacher_id_key": "teacher", "staff_employee_id_key": "HolliHop employee",
			"staff_account_id_key": "panel account", "staff_list_row_key": "number on the list"}[pg.ConstraintName]
		if what == "" {
			return err
		}
		return &LinkedError{"This " + what + " is another employee's already."}
	case "23503": // foreign key
		what := map[string]string{"staff_office_id_fkey": "branch", "staff_teacher_id_fkey": "teacher",
			"staff_account_id_fkey": "panel account"}[pg.ConstraintName]
		if what == "" {
			return err
		}
		return &InputError{"no such " + what}
	}
	return err
}

// Delete removes an employee and their own photo; a teacher's portrait
// stays theirs.
func (s *Service) Delete(ctx context.Context, id int32) error {
	return postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		photo, err := q.DeleteStaff(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil || !photo.Valid {
			return err
		}
		return q.DeletePhoto(ctx, photo.String)
	})
}

// SetPhoto stores data as the employee's photo: a teacher's goes to their
// portrait (spec 37.10), which the results board and the app show too.
func (s *Service) SetPhoto(ctx context.Context, by string, id int32, data []byte) (Employee, error) {
	typ, err := satresults.CheckPortrait(data)
	if err != nil {
		return Employee{}, err
	}
	cur, err := s.Get(ctx, id)
	if err != nil {
		return Employee{}, err
	}
	if cur.Teacher != nil {
		if _, err := s.portraits.SetPortrait(ctx, cur.Teacher.ID, data); err != nil {
			return Employee{}, err
		}
		return s.replacePhoto(ctx, by, id, nil)
	}
	return s.replacePhoto(ctx, by, id, &newPhoto{typ, data})
}

// RemovePhoto takes the photo away, a teacher's portrait with it.
func (s *Service) RemovePhoto(ctx context.Context, by string, id int32) (Employee, error) {
	cur, err := s.Get(ctx, id)
	if err != nil {
		return Employee{}, err
	}
	if cur.Teacher != nil && cur.Portrait {
		if err := s.portraits.RemovePortrait(ctx, cur.Teacher.ID); err != nil {
			return Employee{}, err
		}
	}
	return s.replacePhoto(ctx, by, id, nil)
}

type newPhoto struct {
	typ  string
	data []byte
}

// replacePhoto puts next (or nothing) as the employee's own photo; the old
// one is deleted (a new photo gets a new id: old URLs are cached).
func (s *Service) replacePhoto(ctx context.Context, by string, id int32, next *newPhoto) (Employee, error) {
	err := postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		row, err := q.LockStaff(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		photo := pgtype.Text{}
		if next != nil {
			if photo.String, err = randomID(); err != nil {
				return err
			}
			photo.Valid = true
			if err := q.InsertPhoto(ctx, db.InsertPhotoParams{ID: photo.String, ContentType: next.typ, Data: next.data}); err != nil {
				return err
			}
		}
		if err := q.SetStaffPhoto(ctx, db.SetStaffPhotoParams{ID: id, PhotoID: photo, UpdatedBy: by}); err != nil {
			return err
		}
		if row.PhotoID.Valid {
			return q.DeletePhoto(ctx, row.PhotoID.String)
		}
		return nil
	})
	if err != nil {
		return Employee{}, err
	}
	return s.Get(ctx, id)
}

// Found is a search of the people an employee may be.
type Found struct {
	People []Person `json:"people"`
	// EmployeesMissing: HolliHop didn't answer, so its employees aren't
	// among them.
	EmployeesMissing bool `json:"employees_missing"`
}

// Person is someone an employee can be joined to.
type Person struct {
	Type     string   `json:"type"` // teacher, employee (HolliHop's) or account (the panel's)
	ID       int32    `json:"id"`
	Name     string   `json:"name"`
	Position string   `json:"position"`
	Fired    bool     `json:"fired"`
	Office   bool     `json:"office"` // a teacher who is an account made in the panel (spec 36.6)
	Offices  []string `json:"offices"`
	// StaffID is the employee they are joined to already.
	StaffID *int32 `json:"staff_id"`
}

// Kinds of person.
const (
	KindTeacher  = "teacher"
	KindEmployee = "employee"
	KindAccount  = "account"
)

// Find searches the teachers, the panel's accounts and HolliHop's employees
// by name. Without HolliHop, or while it doesn't answer, its employees are
// left out.
func (s *Service) Find(ctx context.Context, term string) (Found, error) {
	term = oneSpace(term)
	if len([]rune(term)) < 2 {
		return Found{People: []Person{}}, nil
	}
	q := db.New(s.pool)
	linked, err := q.Linked(ctx)
	if err != nil {
		return Found{}, err
	}
	by := map[string]int32{}
	for _, l := range linked {
		for kind, v := range map[string]pgtype.Int4{KindTeacher: l.TeacherID, KindEmployee: l.EmployeeID, KindAccount: l.AccountID} {
			if v.Valid {
				by[fmt.Sprint(kind, v.Int32)] = l.ID
			}
		}
	}
	out := []Person{}
	add := func(p Person) {
		if id, ok := by[fmt.Sprint(p.Type, p.ID)]; ok {
			p.StaffID = &id
		}
		if p.Offices == nil {
			p.Offices = []string{}
		}
		out = append(out, p)
	}
	teachers, err := q.FindTeachers(ctx, term)
	if err != nil {
		return Found{}, err
	}
	for _, t := range teachers {
		add(Person{Type: KindTeacher, ID: t.ID, Name: oneSpace(t.Name), Position: "Teacher", Fired: t.Fired, Office: t.Office})
	}
	accounts, err := q.FindAccounts(ctx, term)
	if err != nil {
		return Found{}, err
	}
	for _, a := range accounts {
		add(Person{Type: KindAccount, ID: a.ID, Name: a.Name, Position: a.Username})
	}
	if s.hh == nil {
		return Found{People: out}, nil
	}
	found, err := s.hh.FindEmployees(ctx, term)
	if err != nil {
		// The teachers and accounts still come; the page says HolliHop's
		// employees are missing.
		return Found{People: out, EmployeesMissing: true}, nil //nolint:nilerr // said in the answer
	}
	for _, e := range found {
		p := Person{Type: KindEmployee, ID: e.ID, Name: oneSpace(e.FirstName + " " + e.LastName), Position: oneSpace(e.Position), Fired: e.Fired}
		for _, o := range e.Offices {
			p.Offices = append(p.Offices, oneSpace(o.Name))
		}
		add(p)
	}
	return Found{People: out}, nil
}

func randomID() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func int4(p *int32) pgtype.Int4 {
	if p == nil {
		return pgtype.Int4{}
	}
	return pgtype.Int4{Int32: *p, Valid: true}
}

func leftAt(left bool) pgtype.Timestamptz {
	if !left {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: time.Now(), Valid: true}
}

func oneSpace(s string) string { return strings.Join(strings.Fields(s), " ") }

// visible drops the characters nobody sees (a zero-width space, a mark that
// turns the writing around), pasted along.
func visible(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.Cf) || (unicode.IsControl(r) && !unicode.IsSpace(r)) {
			return -1
		}
		return r
	}, s)
}

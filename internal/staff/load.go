package staff

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/hollihop"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
	db "github.com/nazacd/makonbook-api/internal/staff/staffdb"
	"github.com/nazacd/makonbook-api/internal/support"
)

// Loading the staff list (spec 44.3): the office's Excel file is read into
// the employees, each joined to the HolliHop teacher or employee they are;
// the folder's pictures become their photos; with Support, the list's
// academic support staff become support teachers of their branches (spec
// 36). Loading it again updates the same rows by their number on the list
// and keeps what was set in the panel.

// LoadedBy is who the employees' rows say wrote them.
const LoadedBy = "Staff list"

// Load is what to load.
type Load struct {
	Rows []ListRow
	// Employees are HolliHop's, read whole; nil when HolliHop wasn't read
	// (then nobody is joined to a HolliHop employee).
	Employees []hollihop.Employee
	// Portraits is a folder of pictures named by the list's number:
	// 12.jpg or 12-any-name.jpg; "" for none.
	Portraits string
	// ReplacePhotos puts the folder's pictures in place of photos already
	// there, a teacher's portrait too: the studio portraits that follow
	// temporary photos. Without it, a photo that is there stays.
	ReplacePhotos bool
	// Support makes the academic support staff support teachers.
	Support *support.Service
}

// Report says what a load did, a line a person.
type Report struct {
	Rows, Cleaners, Added, Updated int
	Kept                           int      // the № is someone else's on the page
	Linked                         []string // joined to HolliHop or an account, and how
	Look                           []string // for a person to check on the Employees page
	NoBranch                       []string
	Photos, PhotosKept, PhotoIssue []string
	Support, SupportSkipped        []string
}

// person is someone on HolliHop's side a row may be.
type person struct {
	kind   string // KindTeacher or KindEmployee
	id     int32
	name   string
	phone  string // E.164, or ""
	fired  bool
	office bool // an office account (spec 36.6)
	// The HolliHop employee's position.
	position string
}

func (p person) String() string {
	what := "HolliHop teacher"
	switch {
	case p.kind == KindEmployee:
		what = "HolliHop employee"
	case p.office:
		what = "office account"
	}
	return fmt.Sprintf("%s %d %s", what, p.id, p.name)
}

// isCleaner: the owner keeps cleaners off the Employees page.
func isCleaner(position string) bool {
	p := strings.ToUpper(position)
	return strings.Contains(p, "CLEANER") || strings.Contains(p, "FARROSH") || strings.Contains(p, "УБОРЩ")
}

// isSupport: the list's academic support staff, interns too.
func isSupport(position string) bool {
	return strings.HasPrefix(strings.ToUpper(strings.TrimSpace(position)), "ACADEMIC SUPPORT")
}

// Load reads the list into the employees.
func (s *Service) Load(ctx context.Context, in Load) (Report, error) {
	var rep Report
	q := db.New(s.pool)
	offices, err := q.Offices(ctx)
	if err != nil {
		return rep, err
	}
	officeByName := map[string]int32{}
	for _, o := range offices {
		officeByName[heading(o.Name)] = o.ID
	}
	teachers, err := q.Teachers(ctx)
	if err != nil {
		return rep, err
	}
	var hh []person
	for _, t := range teachers {
		phone := t.LoginPhone.String
		if phone == "" {
			phone, _ = people.NormalizePhone(t.PhoneRaw)
		}
		hh = append(hh, person{kind: KindTeacher, id: t.ID, name: oneSpace(t.FirstName + " " + t.LastName), phone: phone,
			fired: t.Fired, office: t.Source == "office"})
	}
	employees := map[int32]person{}
	for _, e := range in.Employees {
		phone, _ := people.NormalizePhone(e.Mobile)
		p := person{kind: KindEmployee, id: e.ID, name: oneSpace(e.FirstName + " " + e.LastName), phone: phone, fired: e.Fired,
			position: oneSpace(e.Position)}
		hh = append(hh, p)
		employees[e.ID] = p
	}
	linked, err := q.Linked(ctx)
	if err != nil {
		return rep, err
	}
	joined := map[string]int32{} // kind+id: the employee joined to them
	for _, l := range linked {
		if l.TeacherID.Valid {
			joined[fmt.Sprint(KindTeacher, l.TeacherID.Int32)] = l.ID
		}
		if l.EmployeeID.Valid {
			joined[fmt.Sprint(KindEmployee, l.EmployeeID.Int32)] = l.ID
		}
	}

	type loaded struct {
		row     ListRow
		id      int32
		name    string
		phone   string
		office  *int32
		teacher *int32
	}
	var done []loaded
	for _, r := range in.Rows {
		rep.Rows++
		if isCleaner(r.Position) {
			rep.Cleaners++
			continue
		}
		name := displayName(r.Name)
		who := fmt.Sprintf("%d %s", r.No, name)
		phone, ok := people.NormalizePhone(r.Phone)
		if !ok {
			phone = strings.TrimSpace(r.Phone)
		}
		var office *int32
		if id, ok := officeByName[heading(r.Branch)]; ok {
			office = &id
		} else {
			rep.NoBranch = append(rep.NoBranch, fmt.Sprintf("%s: %q", who, r.Branch))
		}
		cur, err := q.StaffByRow(ctx, pgtype.Int4{Int32: r.No, Valid: true})
		exists := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return rep, err
		}
		if exists && !namesAgree(name, cur.Name) {
			// The list renumbered, or someone else under the number.
			rep.Look = append(rep.Look, fmt.Sprintf("%s: № %d is %s on the Employees page: not changed", who, r.No, cur.Name))
			rep.Kept++
			continue
		}
		self := int32(-1)
		if exists {
			self = cur.ID
		}
		free := func(p person) bool {
			id, ok := joined[fmt.Sprint(p.kind, p.id)]
			return !ok || id == self
		}
		var teacher, employee *int32
		var empName, empPosition string
		if exists {
			teacher, employee = ptr(cur.TeacherID), ptr(cur.EmployeeID)
			empName, empPosition = cur.EmployeeName, cur.EmployeePosition
			if employee != nil {
				if e, ok := employees[*employee]; ok {
					empName, empPosition = e.name, e.position
				}
			}
		}
		for _, kind := range []string{KindTeacher, KindEmployee} {
			if (kind == KindTeacher && teacher != nil) || (kind == KindEmployee && employee != nil) {
				continue
			}
			p, how, look := match(name, phone, hh, kind)
			if look != "" {
				rep.Look = append(rep.Look, who+": "+look)
			}
			if p == nil {
				continue
			}
			if !free(*p) {
				rep.Look = append(rep.Look, fmt.Sprintf("%s: would be %s (%s), who is joined to another employee", who, p, how))
				continue
			}
			joined[fmt.Sprint(p.kind, p.id)] = self
			id := p.id
			if kind == KindTeacher {
				teacher = &id
			} else {
				employee, empName, empPosition = &id, p.name, p.position
			}
			line := fmt.Sprintf("%s: %s, by %s", who, p, how)
			if p.fired {
				line += "; HolliHop has them as left"
			}
			rep.Linked = append(rep.Linked, line)
		}
		if exists {
			_, err = q.UpdateStaff(ctx, db.UpdateStaffParams{ID: cur.ID, Name: name, OfficeID: int4(office), Position: r.Position,
				Phone: phone, Note: r.Note, TeacherID: int4(teacher), EmployeeID: int4(employee), AccountID: cur.AccountID,
				EmployeeName: empName, EmployeePosition: empPosition, Gone: cur.LeftAt.Valid, UpdatedBy: LoadedBy})
			rep.Updated++
		} else {
			self, err = q.InsertStaff(ctx, db.InsertStaffParams{Name: name, OfficeID: int4(office), Position: r.Position, Phone: phone,
				Note: r.Note, ListRow: pgtype.Int4{Int32: r.No, Valid: true}, TeacherID: int4(teacher), EmployeeID: int4(employee),
				EmployeeName: empName, EmployeePosition: empPosition, UpdatedBy: LoadedBy})
			rep.Added++
		}
		if err := taken(err); err != nil {
			return rep, fmt.Errorf("%s: %w", who, err)
		}
		if teacher != nil {
			joined[fmt.Sprint(KindTeacher, *teacher)] = self
		}
		if employee != nil {
			joined[fmt.Sprint(KindEmployee, *employee)] = self
		}
		done = append(done, loaded{row: r, id: self, name: name, phone: phone, office: office, teacher: teacher})
	}

	if in.Portraits != "" {
		byRow := map[int32]int32{}
		for _, d := range done {
			byRow[d.row.No] = d.id
		}
		if err := s.loadPortraits(ctx, in.Portraits, in.ReplacePhotos, byRow, &rep); err != nil {
			return rep, err
		}
	}

	if in.Support != nil {
		for _, d := range done {
			if !isSupport(d.row.Position) {
				continue
			}
			who := fmt.Sprintf("%d %s", d.row.No, d.name)
			line, err := s.seedSupport(ctx, in.Support, d.id, d.name, d.phone, d.office, d.teacher)
			if err != nil {
				return rep, fmt.Errorf("%s: %w", who, err)
			}
			if strings.HasPrefix(line, "skipped: ") {
				rep.SupportSkipped = append(rep.SupportSkipped, who+": "+strings.TrimPrefix(line, "skipped: "))
			} else {
				rep.Support = append(rep.Support, who+": "+line)
			}
		}
	}
	return rep, nil
}

// match finds who on HolliHop's side of a kind a row is, how, and what a
// person should look at.
func match(name, phone string, hh []person, kind string) (*person, string, string) {
	look := ""
	if phone != "" {
		var other *person
		for i, p := range hh {
			if p.kind != kind || p.phone != phone {
				continue
			}
			if namesAgree(name, p.name) {
				return &hh[i], "phone and name", ""
			}
			if other == nil {
				other = &hh[i]
			}
		}
		if other != nil {
			look = fmt.Sprintf("the number is %s's, another name: not joined to them", other)
		}
	}
	for _, fired := range []bool{false, true} {
		var exact, near []int
		for i, p := range hh {
			if p.kind != kind || p.fired != fired {
				continue
			}
			e, n := sameName(name, p.name)
			if e {
				exact = append(exact, i)
			} else if n {
				near = append(near, i)
			}
		}
		switch {
		case len(exact) == 1:
			return &hh[exact[0]], "name", look
		case len(exact) > 1:
			return nil, "", join(look, fmt.Sprintf("%d of HolliHop's people have this name: choose on the Employees page", len(exact)))
		case len(near) == 1:
			return &hh[near[0]], "a near spelling of the name", look
		case len(near) > 1:
			return nil, "", join(look, fmt.Sprintf("%d of HolliHop's people have a name spelt nearly so: choose on the Employees page", len(near)))
		}
	}
	return nil, "", look
}

func join(a, b string) string {
	if a == "" {
		return b
	}
	return a + "; " + b
}

// portraitFile is a picture named by the list's number, then anything.
var portraitFile = regexp.MustCompile(`(?i)^([0-9]+)(?:[-_ .][^/]*)?\.(?:jpe?g|png|webp)$`)

// loadPortraits sets the folder's pictures as photos, of those who have
// none: a photo set in the panel, and a teacher's portrait, stay, unless
// replace says the pictures take their place.
func (s *Service) loadPortraits(ctx context.Context, dir string, replace bool, byRow map[int32]int32, rep *Report) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("the portraits' folder: %w", err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, e := range entries {
		m := portraitFile.FindStringSubmatch(e.Name())
		if e.IsDir() || m == nil {
			continue
		}
		no, _ := strconv.ParseInt(m[1], 10, 32)
		id, ok := byRow[int32(no)]
		if !ok {
			rep.PhotoIssue = append(rep.PhotoIssue, e.Name()+": nobody on the list has this number")
			continue
		}
		cur, err := s.Get(ctx, id)
		if err != nil {
			return err
		}
		who := fmt.Sprintf("%d %s", no, cur.Name)
		if cur.PhotoURL != nil && !replace {
			what := "has a photo"
			if cur.Portrait {
				what = "keeps their teacher portrait"
			}
			rep.PhotosKept = append(rep.PhotosKept, who+": "+what)
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name())) //nolint:gosec // the office's own folder, by name from the listing
		if err != nil {
			return err
		}
		if _, err := s.SetPhoto(ctx, LoadedBy, id, data); err != nil {
			rep.PhotoIssue = append(rep.PhotoIssue, fmt.Sprintf("%s: %s", e.Name(), err))
			continue
		}
		line := who
		if cur.Teacher != nil {
			line += " (their teacher portrait too)"
		}
		if cur.PhotoURL != nil {
			line += ", in place of the one there"
		}
		rep.Photos = append(rep.Photos, line)
	}
	return nil
}

// seedSupport makes one of the list's academic support staff a support
// teacher of their branch: a HolliHop teacher as they are, anyone else as an
// office account (spec 36.6) by their number, which the support teachers
// sign in with: without one, nobody is made. The support rules decide the
// rest; what they refuse is skipped and said why. It answers a line for the
// report, "skipped: …" for one not made.
func (s *Service) seedSupport(ctx context.Context, svc *support.Service, staffID int32, name, phone string, office, teacher *int32) (string, error) {
	cur, err := s.Get(ctx, staffID)
	if err != nil {
		return "", err
	}
	photo := ""
	if cur.PhotoURL != nil && !cur.Portrait {
		photo = strings.TrimPrefix(*cur.PhotoURL, photoPath)
	}
	if office == nil {
		return "skipped: no branch", nil
	}
	if teacher != nil {
		on, err := svc.IsSupportTeacher(ctx, *teacher)
		if err != nil {
			return "", err
		}
		if on {
			return "skipped: a support teacher already", nil
		}
		login, err := db.New(s.pool).TeacherLoginPhone(ctx, *teacher)
		if err != nil {
			return "", err
		}
		if login == "" {
			if phone != "" {
				return "skipped: no phone in HolliHop to sign in with (the list has one: add it in HolliHop)", nil
			}
			return "skipped: no phone in HolliHop to sign in with", nil
		}
		_, err = svc.AddTeacher(ctx, scope.Offices{All: true}, LoadedBy,
			support.TeacherInput{TeacherID: *teacher, OfficeID: *office, Active: true, NoticeHours: 2, Subjects: []string{}})
		if line, ok := supportRefused(err); ok {
			return line, nil
		}
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("added, HolliHop teacher %d", *teacher), nil
	}
	if phone == "" {
		return "skipped: no phone on the list to sign in with", nil
	}
	if _, ok := people.NormalizeMobile(phone); !ok {
		return "skipped: the list's phone isn't a mobile number to sign in with", nil
	}
	first, last := splitName(name)
	if last == "" {
		return "skipped: the list has one name only", nil
	}
	// Vouched for in their branch only: the sync joins the account by itself
	// to a HolliHop card that teaches there (spec 36.6).
	out, err := svc.CreateAccount(ctx, scope.Offices{IDs: []int32{*office}}, support.Maker{Name: LoadedBy},
		support.NewAccountInput{AccountInput: support.AccountInput{FirstName: first, LastName: last, Phone: phone},
			TeacherInput: support.TeacherInput{OfficeID: *office, Active: true, NoticeHours: 2, Subjects: []string{}}})
	if line, ok := supportRefused(err); ok {
		return line, nil
	}
	if err != nil {
		return "", err
	}
	q := db.New(s.pool)
	if err := q.SetStaffTeacher(ctx, db.SetStaffTeacherParams{ID: staffID, TeacherID: pgtype.Int4{Int32: out.Profile.ID, Valid: true},
		UpdatedBy: LoadedBy}); err != nil {
		return "", err
	}
	// A photo the employee has becomes the account's portrait.
	if photo != "" {
		if err := givePortrait(ctx, q, out.Profile.ID, photo, LoadedBy, staffID); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("added, an office account (%s %s, %s)", first, last, people.MaskPhone(phone)), nil
}

// supportRefused is what the support rules refused, as a report line.
func supportRefused(err error) (string, bool) {
	var phoneErr *support.PhoneError
	var state *support.StateError
	var input *support.InputError
	switch {
	case errors.As(err, &phoneErr):
		return "skipped: " + phoneErr.Message, true
	case errors.As(err, &state):
		return "skipped: " + state.Message, true
	case errors.As(err, &input):
		return "skipped: " + input.Message, true
	}
	return "", false
}

func ptr(v pgtype.Int4) *int32 {
	if !v.Valid {
		return nil
	}
	return &v.Int32
}

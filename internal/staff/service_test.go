package staff

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/admin"
	"github.com/nazacd/makonbook-api/internal/hollihop"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
	"github.com/nazacd/makonbook-api/internal/satresults"
	"github.com/nazacd/makonbook-api/internal/support"
)

// Made-up people. Teacher 101 has a phone to sign in with; 102 has a
// portrait already; 103's number is on the list under an intern's name; 104
// left HolliHop. HolliHop's employee 501 is a cashier.
const fixtures = `
INSERT INTO offices (id, name) VALUES (3, 'NOVZA'), (9, 'BUXORO');
INSERT INTO teachers (id, first_name, last_name, phone_raw, login_phone, fired) VALUES
  (101, 'Kamron', 'Yusupov', '+998901110001', '+998901110001', false),
  (102, 'Nodira', 'Xolmatova', '', NULL, false),
  (103, 'Bekzod', 'Turgunov', '+998901110003', '+998901110003', false),
  (104, 'Zarina', 'Qodirova', '', NULL, true);
INSERT INTO photos (id, content_type, data) VALUES ('old-portrait', 'image/jpeg', '\x00');
INSERT INTO teacher_portraits (teacher_id, photo_id) VALUES (102, 'old-portrait');
`

type fakeHH struct{ employees []hollihop.Employee }

func (f fakeHH) GetEmployee(_ context.Context, id int32) (hollihop.Employee, bool, error) {
	for _, e := range f.employees {
		if e.ID == id {
			return e, true, nil
		}
	}
	return hollihop.Employee{}, false, nil
}

func (f fakeHH) FindEmployees(_ context.Context, term string) ([]hollihop.Employee, error) {
	var out []hollihop.Employee
	for _, e := range f.employees {
		if strings.Contains(strings.ToLower(e.FirstName+" "+e.LastName), strings.ToLower(term)) {
			out = append(out, e)
		}
	}
	return out, nil
}

type downHH struct{ fakeHH }

func (downHH) FindEmployees(context.Context, string) ([]hollihop.Employee, error) {
	return nil, errors.New("timeout")
}

var cashier = hollihop.Employee{ID: 501, FirstName: "Malika", LastName: "Rasulova", Position: "Kassir", Mobile: "+998901110010"}

func picture(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 30, 40))
	img.Set(3, 4, color.RGBA{200, 10, 10, 255})
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func setup(t *testing.T) (*Service, *pgxpool.Pool) {
	t.Helper()
	pool := testdb.New(t)
	if _, err := pool.Exec(t.Context(), fixtures); err != nil {
		t.Fatal(err)
	}
	return NewService(pool, fakeHH{[]hollihop.Employee{cashier}}, satresults.NewService(pool, nil)), pool
}

func byRow(t *testing.T, s *Service, no int32) Employee {
	t.Helper()
	list, err := s.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range list.Employees {
		if e.ListRow != nil && *e.ListRow == no {
			return e
		}
	}
	t.Fatalf("no employee %d", no)
	return Employee{}
}

func lines(l []string, has string) bool {
	for _, s := range l {
		if strings.Contains(s, has) {
			return true
		}
	}
	return false
}

// The staff list loaded: joined to HolliHop by phone and name, by name, by
// a near spelling, not by someone else's number; photos for those with
// none; the academic support staff with a phone made support teachers; and
// loaded again, the same people updated.
func TestLoad(t *testing.T) {
	s, pool := setup(t)
	ctx := t.Context()
	dir := t.TempDir()
	pic := picture(t)
	for _, name := range []string{"1-yusupov.jpg", "2.jpg", "7-alimov.jpg", "99-nobody.jpg", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), pic, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	rows := []ListRow{
		{No: 1, Name: "YUSUPOV KAMRON", Branch: "Novza", Position: "ACADEMIC SUPPORT / AFTERNOON", Phone: "998901110001"},
		{No: 2, Name: "NODIRA HOLMATOVA", Branch: "Buxoro", Position: "TEACHER"},
		{No: 3, Name: "JAVLONBEK SATTOROV", Branch: "Novza", Position: "ACADEMIC SUPPORT / AFTERNOON INTERN", Phone: "998901110003"},
		{No: 4, Name: "MALIKA RASULOVA", Branch: "Novza", Position: "CASHIER", Phone: "+998 90 111 00 10"},
		{No: 5, Name: "SHOIRA BOZORBOYEVA", Branch: "Novza", Position: "CLEANER"},
		{No: 6, Name: "OZODA XAYDAROVA", Branch: "Gallaorol", Position: "ACADEMIC SUPPORT", Phone: "998901110006"},
		{No: 7, Name: "DAVRON ISMOILOV", Branch: "Buxoro", Position: "ACADEMIC SUPPORT / FULL", Phone: "998901110007"},
		{No: 8, Name: "LAYLO MAHKAMOVA", Branch: "Novza", Position: "ACADEMIC SUPPORT"},
		{No: 9, Name: "ZARINA QODIROVA", Branch: "Buxoro", Position: "TEACHER"},
	}
	sup := support.NewService(pool, time.UTC, nil)
	rep, err := s.Load(ctx, Load{Rows: rows, Employees: []hollihop.Employee{cashier}, Portraits: dir, Support: sup})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Rows != 9 || rep.Cleaners != 1 || rep.Added != 8 || rep.Updated != 0 {
		t.Fatalf("counts: %+v", rep)
	}
	for _, want := range []struct {
		no      int32
		teacher int32
	}{{1, 101}, {2, 102}, {9, 104}} {
		if e := byRow(t, s, want.no); e.Teacher == nil || e.Teacher.ID != want.teacher {
			t.Errorf("%d: teacher %+v", want.no, e.Teacher)
		}
	}
	if !lines(rep.Linked, "by a near spelling") || !lines(rep.Linked, "HolliHop has them as left") || !lines(rep.Linked, "phone and name") {
		t.Errorf("joined: %q", rep.Linked)
	}
	if e := byRow(t, s, 3); e.Teacher != nil || !lines(rep.Look, "3 Javlonbek Sattorov: the number is HolliHop teacher 103") {
		t.Errorf("someone else's number: %+v, %q", e.Teacher, rep.Look)
	}
	if e := byRow(t, s, 4); e.HolliHop == nil || e.HolliHop.ID != 501 || e.HolliHop.Position != "Kassir" || e.Phone != "+998901110010" ||
		e.Name != "Malika Rasulova" || e.OfficeName != "NOVZA" {
		t.Errorf("the cashier: %+v", e)
	}
	if e := byRow(t, s, 6); e.OfficeID != nil || !lines(rep.NoBranch, "Gallaorol") {
		t.Errorf("no such branch: %+v, %q", e, rep.NoBranch)
	}

	// Photos: a teacher with none gets it as their portrait, one with a
	// portrait keeps it.
	if e := byRow(t, s, 1); e.PhotoURL == nil || !e.Portrait {
		t.Errorf("1's portrait: %+v", e)
	}
	if e := byRow(t, s, 2); e.PhotoURL == nil || *e.PhotoURL != "/v1/admin/photos/old-portrait" || !lines(rep.PhotosKept, "teacher portrait") {
		t.Errorf("2 keeps the portrait: %+v, %q", e.PhotoURL, rep.PhotosKept)
	}
	if !lines(rep.PhotoIssue, "99-nobody.jpg") || len(rep.Photos) != 2 {
		t.Errorf("photos: %q, %q", rep.Photos, rep.PhotoIssue)
	}

	// Support: HolliHop's teacher added, an account made for one HolliHop
	// doesn't know; the intern with a teacher's number, the one with no
	// branch and the one with no phone skipped.
	if on, _ := sup.IsSupportTeacher(ctx, 101); !on {
		t.Error("101 isn't a support teacher")
	}
	acc := byRow(t, s, 7)
	if acc.Teacher == nil || acc.Teacher.ID > -1000001 || acc.PhotoURL == nil || !acc.Portrait {
		t.Fatalf("7's account: %+v", acc)
	}
	if on, _ := sup.IsSupportTeacher(ctx, acc.Teacher.ID); !on {
		t.Error("7's account isn't a support teacher")
	}
	if len(rep.Support) != 2 || len(rep.SupportSkipped) != 3 || !lines(rep.SupportSkipped, "6 Ozoda Xaydarova: no branch") ||
		!lines(rep.SupportSkipped, "8 Laylo Mahkamova: no phone") {
		t.Errorf("support: %q, skipped %q", rep.Support, rep.SupportSkipped)
	}

	// The profile: a teacher who signs in to the panel finds their photo and
	// the list's details.
	photo, entry, err := admin.NewService(pool, nil).StaffEntry(ctx, admin.Principal{MemberType: admin.TypeTeacher, MemberID: 101})
	if err != nil || photo == nil || entry == nil || entry.Position != "ACADEMIC SUPPORT / AFTERNOON" || entry.Office != "NOVZA" {
		t.Errorf("profile: %v %v %+v", err, photo, entry)
	}
	photo, entry, err = admin.NewService(pool, nil).StaffEntry(ctx, admin.Principal{MemberType: admin.TypeEmployee, MemberID: 501})
	if err != nil || photo != nil || entry == nil || entry.Name != "Malika Rasulova" {
		t.Errorf("the cashier's profile: %v %v %+v", err, photo, entry)
	}

	// Again: the same people, what the panel set kept.
	if _, err := s.Update(ctx, "boss", byRow(t, s, 3).ID, Input{Name: "Javlonbek Sattorov", Position: "Intern", Left: true}); err != nil {
		t.Fatal(err)
	}
	rep, err = s.Load(ctx, Load{Rows: rows, Employees: []hollihop.Employee{cashier}, Portraits: dir, Support: sup})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Added != 0 || rep.Updated != 8 || len(rep.Photos) != 0 || len(rep.Support) != 0 || !lines(rep.SupportSkipped, "a support teacher already") {
		t.Errorf("again: %+v", rep)
	}
	if e := byRow(t, s, 3); e.LeftAt == nil || e.Position != "ACADEMIC SUPPORT / AFTERNOON INTERN" {
		t.Errorf("again, 3: %+v", e)
	}
	if e := byRow(t, s, 7); e.Teacher == nil || e.Teacher.ID != acc.Teacher.ID {
		t.Errorf("again, 7: %+v", e.Teacher)
	}

	// The studio portraits after temporary photos: with ReplacePhotos the
	// folder's pictures take the place of those there (7's account's
	// portrait); someone with none just gets theirs; nobody else changes.
	studio := t.TempDir()
	for _, name := range []string{"7-studio.jpg", "4-studio.jpg"} {
		if err := os.WriteFile(filepath.Join(studio, name), pic, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	rep, err = s.Load(ctx, Load{Rows: rows, Employees: []hollihop.Employee{cashier}, Portraits: studio, ReplacePhotos: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Photos) != 2 || len(rep.PhotosKept) != 0 || !lines(rep.Photos, "7 Davron Ismoilov (their teacher portrait too), in place of the one there") {
		t.Errorf("replaced: %q, kept %q, issues %q", rep.Photos, rep.PhotosKept, rep.PhotoIssue)
	}
	if e := byRow(t, s, 7); e.PhotoURL == nil || *e.PhotoURL == *acc.PhotoURL || !e.Portrait {
		t.Errorf("7's new portrait: %+v, was %v", e.PhotoURL, *acc.PhotoURL)
	}
	if e := byRow(t, s, 4); e.PhotoURL == nil || e.Portrait {
		t.Errorf("4's photo: %+v", e)
	}
	if e := byRow(t, s, 2); e.PhotoURL == nil || *e.PhotoURL != "/v1/admin/photos/old-portrait" {
		t.Errorf("2 not in the folder, kept: %+v", e.PhotoURL)
	}
	// The panel takes an office account's portrait away as it does anyone's.
	if e, err := s.RemovePhoto(ctx, "boss", byRow(t, s, 7).ID); err != nil || e.PhotoURL != nil {
		t.Errorf("7's portrait removed: %v, %+v", err, e.PhotoURL)
	}

	// A list renumbered: someone else under № 2 is left alone.
	rep, err = s.Load(ctx, Load{Rows: []ListRow{{No: 2, Name: "BOTIR UMAROV", Position: "DRIVER"}, {No: 1, Name: "Kamron Yusupova", Position: "TEACHER"}}})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Kept != 1 || rep.Updated != 1 || !lines(rep.Look, "№ 2 is Nodira Holmatova") {
		t.Errorf("renumbered: %+v", rep)
	}
	if e := byRow(t, s, 2); e.Name != "Nodira Holmatova" || e.Position != "TEACHER" {
		t.Errorf("renumbered, 2: %+v", e)
	}
}

// The Employees page: added, joined, a photo given to a teacher, found,
// removed.
func TestEmployees(t *testing.T) {
	s, pool := setup(t)
	ctx := t.Context()
	office := int32(3)
	e, err := s.Create(ctx, "boss", Input{Name: "  Botir   Umarov ", OfficeID: &office, Position: "Designer", Phone: "90 111 00 20"})
	if err != nil {
		t.Fatal(err)
	}
	if e.Name != "Botir Umarov" || e.Phone != "+998901110020" || e.OfficeName != "NOVZA" || e.UpdatedBy != "boss" {
		t.Errorf("created: %+v", e)
	}
	pic := picture(t)
	if e, err = s.SetPhoto(ctx, "boss", e.ID, pic); err != nil || e.PhotoURL == nil || e.Portrait {
		t.Fatalf("photo: %v %+v", err, e)
	}
	own := *e.PhotoURL
	// Joined to teacher 103, who has no portrait: the photo becomes it.
	teacher, emp := int32(103), int32(501)
	if e, err = s.Update(ctx, "boss", e.ID, Input{Name: e.Name, OfficeID: &office, TeacherID: &teacher, EmployeeID: &emp}); err != nil {
		t.Fatal(err)
	}
	if !e.Portrait || e.PhotoURL == nil || *e.PhotoURL != own || e.HolliHop == nil || e.HolliHop.Name != "Malika Rasulova" {
		t.Errorf("joined: %+v", e)
	}
	// Another employee can't be joined to them too.
	_, err = s.Create(ctx, "boss", Input{Name: "Someone Else", TeacherID: &teacher})
	var linked *LinkedError
	if !errors.As(err, &linked) {
		t.Errorf("joined twice: %v", err)
	}
	for _, bad := range []Input{{Name: "   "}, {Name: "A", Phone: "12"}, {Name: "A", OfficeID: new(int32(77))}, {Name: "A", EmployeeID: new(int32(9))}} {
		var in *InputError
		if _, err := s.Create(ctx, "boss", bad); !errors.As(err, &in) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	found, err := s.Find(ctx, "turg")
	if p := found.People; err != nil || found.EmployeesMissing || len(p) != 1 || p[0].Type != KindTeacher || p[0].StaffID == nil || *p[0].StaffID != e.ID {
		t.Errorf("found: %v %+v", err, found)
	}
	if found, _ = s.Find(ctx, "malika"); len(found.People) != 1 || found.People[0].Type != KindEmployee || found.People[0].StaffID == nil {
		t.Errorf("found the cashier: %+v", found)
	}
	// HolliHop not answering: the teachers still come.
	down := NewService(pool, downHH{}, satresults.NewService(pool, nil))
	if found, err = down.Find(ctx, "turg"); err != nil || !found.EmployeesMissing || len(found.People) != 1 {
		t.Errorf("HolliHop down: %v %+v", err, found)
	}
	// A teacher's new photo is their portrait; taking it away takes the
	// portrait.
	if e, err = s.SetPhoto(ctx, "boss", e.ID, pic); err != nil || !e.Portrait || *e.PhotoURL == own {
		t.Errorf("new portrait: %v %+v", err, e)
	}
	if _, err := s.SetPhoto(ctx, "boss", e.ID, []byte("not a picture")); !errors.Is(err, satresults.ErrInvalidPortrait) {
		t.Errorf("not a picture: %v", err)
	}
	if e, err = s.RemovePhoto(ctx, "boss", e.ID); err != nil || e.PhotoURL != nil {
		t.Errorf("removed: %v %+v", err, e)
	}
	var portraits int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM teacher_portraits WHERE teacher_id = 103`).Scan(&portraits); err != nil || portraits != 0 {
		t.Errorf("portrait left: %v %d", err, portraits)
	}
	if err := s.Delete(ctx, e.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, e.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted twice: %v", err)
	}
}

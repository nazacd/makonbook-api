package satresults

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/places"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
	db "github.com/nazacd/makonbook-api/internal/satresults/satresultsdb"
)

// Bonuses (spec 37.11, D66): a top score pays its teacher a bonus in so'm,
// per subject, set in the Results settings: the amount of the highest row
// at or below the score. A bonus is never split: a split subject's goes to
// the share marked for it. Every sitting pays in full (a later score of the
// student's takes the points, not the bonus), and the page shows one SAT
// date at a time. A credit that earns no points (spec 37.4) pays no bonus
// either. The Online department has no bonuses: neither its students nor
// the results of students HolliHop doesn't have (match outcome online).

// BonusRow is a score and what it pays.
type BonusRow struct {
	Score  int   `json:"score"`
	Amount int64 `json:"amount"`
}

// BonusTable is what scores pay, per subject. An empty subject pays
// nothing.
type BonusTable struct {
	English []BonusRow `json:"english"`
	Math    []BonusRow `json:"math"`
}

func (t BonusTable) rows(s Subject) []BonusRow {
	if s == Math {
		return t.Math
	}
	return t.English
}

// Of is what a score pays in a subject.
func (t BonusTable) Of(s Subject, score int) int64 {
	var a int64
	for _, r := range t.rows(s) {
		if score >= r.Score {
			a = r.Amount
		}
	}
	return a
}

// maxBonus is the most one score may pay, in so'm.
const maxBonus = 100_000_000

// check says what is wrong with a table, if anything: scores 200 to 800 in
// tens, each higher than the one before, amounts whole so'm above 0.
func (t BonusTable) check() error {
	for _, s := range Subjects {
		rows := t.rows(s)
		name := "Reading and Writing"
		if s == Math {
			name = "Math"
		}
		if len(rows) > 61 {
			return &InputError{name + " has too many rows"}
		}
		for i, r := range rows {
			if r.Score < 200 || r.Score > 800 || r.Score%10 != 0 {
				return &InputError{fmt.Sprintf("%s: a score is 200 to 800, in tens (not %d)", name, r.Score)}
			}
			if i > 0 && r.Score <= rows[i-1].Score {
				return &InputError{name + ": each score is higher than the one before"}
			}
			if r.Amount <= 0 || r.Amount > maxBonus {
				return &InputError{fmt.Sprintf("%s %d: a bonus is above 0 and at most %s so'm", name, r.Score, fmtSom(maxBonus))}
			}
		}
	}
	return nil
}

// defaultBonuses is the school's table (spec 37.11), for settings that
// don't read.
var defaultBonuses = BonusTable{
	English: []BonusRow{{700, 100_000}, {710, 200_000}, {720, 300_000}, {730, 400_000}, {740, 500_000}, {750, 600_000},
		{760, 700_000}, {770, 800_000}, {780, 900_000}, {790, 1_000_000}, {800, 10_000_000}},
	Math: []BonusRow{{770, 100_000}, {780, 200_000}, {790, 300_000}, {800, 400_000}},
}

// bonusesOf reads the settings' table.
func bonusesOf(set db.SettingsRow) BonusTable {
	var t BonusTable
	if err := json.Unmarshal(set.Bonuses, &t); err == nil && t.check() == nil {
		if t.English == nil {
			t.English = []BonusRow{}
		}
		if t.Math == nil {
			t.Math = []BonusRow{}
		}
		return t
	}
	return defaultBonuses
}

// fmtSom writes so'm as people read them: 10 000 000.
func fmtSom(n int64) string {
	s := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// SaveBonuses replaces the bonuses table.
func (s *Service) SaveBonuses(ctx context.Context, t BonusTable, by string) (Settings, error) {
	if t.English == nil {
		t.English = []BonusRow{}
	}
	if t.Math == nil {
		t.Math = []BonusRow{}
	}
	for _, rows := range [][]BonusRow{t.English, t.Math} {
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].Score < rows[j].Score })
	}
	if err := t.check(); err != nil {
		return Settings{}, err
	}
	raw, err := json.Marshal(t)
	if err != nil {
		return Settings{}, err
	}
	if err := db.New(s.pool).SaveBonuses(ctx, db.SaveBonusesParams{Bonuses: raw, UpdatedBy: by}); err != nil {
		return Settings{}, err
	}
	return s.Settings(ctx)
}

// BonusDate is a SAT date with counted results outside Online.
type BonusDate struct {
	Date    string `json:"date"`
	Results int    `json:"results"`
}

// BonusItem is one bonus: a student's top score in a subject.
type BonusItem struct {
	ResultID int64  `json:"result_id"`
	Student  string `json:"student"`
	Subject  string `json:"subject"`
	Score    int    `json:"score"`
	Amount   int64  `json:"amount"`
	Group    string `json:"group"`
	Office   string `json:"office"`
	// Why says why a top score pays nothing, and Teacher whom it counts
	// for (Unpaid only).
	Why       string `json:"why,omitempty"`
	Teacher   string `json:"teacher,omitempty"`
	teacherID int32
}

// BonusTeacher is a teacher's bonuses for one date.
type BonusTeacher struct {
	ID       int32       `json:"id"`
	Name     string      `json:"name"`
	PhotoURL *string     `json:"photo_url"`
	Offices  []string    `json:"offices"`
	Total    int64       `json:"total"`
	Items    []BonusItem `json:"items"`
}

// BonusPage is the bonuses of one SAT date (spec 37.11).
type BonusPage struct {
	Dates    []BonusDate    `json:"dates"`
	Date     string         `json:"date"` // "" when nothing is counted yet
	Place    places.Filter  `json:"place"`
	Places   places.Options `json:"places"` // the places results came from, for the filter
	Total    int64          `json:"total"`
	Teachers []BonusTeacher `json:"teachers"`
	// NoTeacher: bonuses with nobody to pay, to fix on the certificate.
	NoTeacher []BonusItem `json:"no_teacher"`
	// Unpaid: top scores that pay nothing (spec 37.4), with why.
	Unpaid []BonusItem `json:"unpaid"`
	// Waiting: the date's certificates a person hasn't settled yet.
	Waiting int        `json:"waiting"`
	Table   BonusTable `json:"table"`
}

// online says whether a part is Online's, which has no bonuses: an office
// of the Online department, or a student HolliHop doesn't have.
func (b ledger) online(r db.CountedRow, pt part) bool {
	return r.MatchOutcome == string(Online) || b.pl.Dept(pt.officeID) == places.Online
}

// Bonuses is the bonuses of one SAT date, the newest when day is zero, in a
// place (spec 38.5's filter; the Online department is never one).
func (s *Service) Bonuses(ctx context.Context, sc scope.Offices, day time.Time, place places.Filter) (BonusPage, error) {
	q := db.New(s.pool)
	b, err := s.ledger(ctx, sc)
	if err != nil {
		return BonusPage{}, err
	}
	p, err := b.place(Period{Place: place})
	if err != nil {
		return BonusPage{}, err
	}
	if p.Place.Dept == places.Online {
		p.Place = places.Filter{} // an old link: Online has no bonuses
	}
	table := bonusesOf(b.set)
	opts := b.pl.Options(b.offices)
	opts.Online = []places.Branch{}
	out := BonusPage{Dates: []BonusDate{}, Place: p.Place, Places: opts, Teachers: []BonusTeacher{},
		NoTeacher: []BonusItem{}, Unpaid: []BonusItem{}, Table: table}
	// The dates: those with a result outside Online, newest first.
	perDate := map[time.Time]map[int64]bool{}
	for _, sj := range b.subjects {
		for _, pt := range sj.parts {
			if !b.online(sj.row, pt) {
				d := sj.row.TestDate.Time
				if perDate[d] == nil {
					perDate[d] = map[int64]bool{}
				}
				perDate[d][sj.row.ID] = true
			}
		}
	}
	days := make([]time.Time, 0, len(perDate))
	for d := range perDate {
		days = append(days, d)
	}
	sort.Slice(days, func(i, j int) bool { return days[i].After(days[j]) })
	for _, d := range days {
		out.Dates = append(out.Dates, BonusDate{Date: d.Format(time.DateOnly), Results: len(perDate[d])})
	}
	if day.IsZero() {
		if len(days) == 0 {
			return out, nil
		}
		day = days[0]
	}
	out.Date = day.Format(time.DateOnly)
	if n, err := q.WaitingOn(ctx, date(day)); err == nil {
		out.Waiting = int(n)
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return BonusPage{}, err
	}
	p.From, p.To = day, day
	byTeacher := map[int32]*BonusTeacher{}
	offices := map[int32]map[string]bool{}
	var ids []int32
	for _, sj := range b.subjects {
		kept := b.in(p, sj)
		if len(kept) == 0 {
			continue
		}
		r := sj.row
		subj := Subject(r.Subject)
		sc := int(score(subj, r.ReadingWriting, r.Math))
		amount := table.Of(subj, sc)
		if amount <= 0 {
			continue
		}
		// The part that gets the bonus, when it is in the place looked at
		// and not Online's.
		var pt *part
		for i := range kept {
			if kept[i].bonus {
				pt = &kept[i]
				break
			}
		}
		if pt == nil || b.online(r, *pt) {
			continue
		}
		it := BonusItem{ResultID: r.ID, Student: student(r), Subject: string(subj), Score: sc, Amount: amount,
			Group: pt.groupName, Office: pt.officeName}
		switch {
		case pt.noPoints != "":
			it.Amount, it.Why, it.Teacher, it.teacherID = 0, pt.noPoints, pt.teacherName, pt.teacherID
			out.Unpaid = append(out.Unpaid, it)
		case pt.teacherID == 0:
			out.NoTeacher = append(out.NoTeacher, it)
		default:
			t := byTeacher[pt.teacherID]
			if t == nil {
				t = &BonusTeacher{ID: pt.teacherID, Name: pt.teacherName, Items: []BonusItem{}}
				byTeacher[pt.teacherID] = t
				offices[pt.teacherID] = map[string]bool{}
				ids = append(ids, pt.teacherID)
			}
			t.Items = append(t.Items, it)
			t.Total += amount
			out.Total += amount
			if pt.officeName != "" {
				offices[pt.teacherID][pt.officeName] = true
			}
		}
	}
	all := append([]int32(nil), ids...)
	for _, it := range out.Unpaid {
		if it.teacherID != 0 {
			all = append(all, it.teacherID)
		}
	}
	names, err := s.teacherNamesOf(ctx, all)
	if err != nil {
		return BonusPage{}, err
	}
	for i, it := range out.Unpaid {
		if it.teacherID != 0 {
			out.Unpaid[i].Teacher = names.row(it.teacherID, it.Teacher).Name
		}
	}
	for _, id := range ids {
		t := byTeacher[id]
		row := names.row(id, t.Name)
		t.Name, t.PhotoURL = row.Name, row.PhotoURL
		t.Offices = []string{}
		for o := range offices[id] {
			t.Offices = append(t.Offices, o)
		}
		sort.Strings(t.Offices)
		sort.SliceStable(t.Items, func(i, j int) bool {
			if t.Items[i].Amount != t.Items[j].Amount {
				return t.Items[i].Amount > t.Items[j].Amount
			}
			return t.Items[i].Student < t.Items[j].Student
		})
		out.Teachers = append(out.Teachers, *t)
	}
	sort.SliceStable(out.Teachers, func(i, j int) bool {
		if out.Teachers[i].Total != out.Teachers[j].Total {
			return out.Teachers[i].Total > out.Teachers[j].Total
		}
		return out.Teachers[i].Name < out.Teachers[j].Name
	})
	return out, nil
}

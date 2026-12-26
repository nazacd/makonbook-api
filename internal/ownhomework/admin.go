package ownhomework

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/ownhomework/ownhomeworkdb"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
)

// The office's side (spec 46.10): the switches and limits, the groups that
// had no homework lately (a plain list, by branch and name), and what
// reading PDFs uses.

// Settings are the switches and limits.
type Settings struct {
	RemindersOn  bool      `json:"reminders_on"`
	ImportOn     bool      `json:"import_on"`
	MaxMB        int       `json:"max_mb"`
	MaxPages     int       `json:"max_pages"`
	PerDay       int       `json:"per_day"`
	MonthDollars int       `json:"month_dollars"`
	UpdatedBy    *string   `json:"updated_by"`
	UpdatedAt    time.Time `json:"updated_at"`
	// ImportReady: the server has what reading needs (a key and the bucket).
	ImportReady bool `json:"import_ready"`
	UsedMonth   int  `json:"used_month"` // imports this month, everyone's
	// What they cost this month, and what is left of month_dollars.
	UsedDollars float64 `json:"used_dollars"`
	LeftDollars float64 `json:"left_dollars"`
}

func (s *Service) Settings(ctx context.Context) (Settings, error) {
	q := s.q()
	r, err := q.Settings(ctx)
	if err != nil {
		return Settings{}, err
	}
	used, err := q.ImportsSince(ctx, stamp(s.monthStart(s.now())))
	if err != nil {
		return Settings{}, err
	}
	spent, err := q.SpentInMonth(ctx, date(s.month()))
	return Settings{RemindersOn: r.RemindersOn, ImportOn: r.ImportOn, MaxMB: int(r.MaxMb), MaxPages: int(r.MaxPages), PerDay: int(r.PerDay),
		MonthDollars: int(r.MonthDollars), UpdatedBy: textPtr(r.UpdatedBy), UpdatedAt: r.UpdatedAt.Time.UTC(), ImportReady: s.canAI && s.store != nil,
		UsedMonth: int(used), UsedDollars: dollars(spent), LeftDollars: dollars(max(0, dollarsMicro(r.MonthDollars)-spent))}, err
}

// SettingsChange is what is changed: the reminders (the homework right), and
// the import's switch and limits (homework_costs).
type SettingsChange struct {
	RemindersOn  *bool `json:"reminders_on"`
	ImportOn     *bool `json:"import_on"`
	MaxMB        *int  `json:"max_mb"`
	MaxPages     *int  `json:"max_pages"`
	PerDay       *int  `json:"per_day"`
	MonthDollars *int  `json:"month_dollars"`
}

// Costs says whether the change touches what importing costs.
func (c SettingsChange) Costs() bool {
	return c.ImportOn != nil || c.MaxMB != nil || c.MaxPages != nil || c.PerDay != nil || c.MonthDollars != nil
}

func (s *Service) SaveSettings(ctx context.Context, by string, in SettingsChange) (Settings, error) {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := ownhomeworkdb.New(tx)
		if err := q.LockLimits(ctx, lockLimits); err != nil {
			return err
		}
		r, err := q.Settings(ctx)
		if err != nil {
			return err
		}
		p := ownhomeworkdb.SaveSettingsParams{ImportOn: r.ImportOn, MaxMb: r.MaxMb, MaxPages: r.MaxPages, PerDay: r.PerDay, MonthDollars: r.MonthDollars,
			RemindersOn: r.RemindersOn, UpdatedBy: text(by), Now: stamp(s.now())}
		if in.RemindersOn != nil {
			p.RemindersOn = *in.RemindersOn
		}
		if in.ImportOn != nil {
			p.ImportOn = *in.ImportOn
		}
		for _, x := range []struct {
			v         *int
			low, high int
			what      string
			to        func(int)
		}{
			{in.MaxMB, 1, 40, "The size is 1 to 40 MB.", func(n int) { p.MaxMb = int16(n) }},                                           //nolint:gosec // checked below
			{in.MaxPages, 1, 100, "The pages are 1 to 100.", func(n int) { p.MaxPages = int16(n) }},                                    //nolint:gosec // checked below
			{in.PerDay, 0, 100, "Imports a teacher a day: 0 to 100.", func(n int) { p.PerDay = int16(n) }},                             //nolint:gosec // checked below
			{in.MonthDollars, 0, 1000, "What reading may cost a month: 0 to 1000 dollars.", func(n int) { p.MonthDollars = int32(n) }}, //nolint:gosec // checked below
		} {
			switch {
			case x.v == nil:
			case *x.v < x.low || *x.v > x.high:
				return &InputError{x.what}
			default:
				x.to(*x.v)
			}
		}
		if err := q.SaveSettings(ctx, p); err != nil {
			return err
		}
		if p.MonthDollars > r.MonthDollars {
			return q.WakeImports(ctx, []string{problemMonth}) // there may be money again
		}
		return nil
	})
	if err != nil {
		return Settings{}, err
	}
	return s.Settings(ctx)
}

// OfficeGroup is a group and its homework over the days asked.
type OfficeGroup struct {
	ID         int32       `json:"id"`
	Name       string      `json:"name"`
	OfficeID   int32       `json:"office_id"`
	OfficeName string      `json:"office_name"`
	Teachers   []string    `json:"teachers"`
	Lessons    []OfficeDay `json:"lessons"` // oldest first
	Without    int         `json:"without"` // lessons with no homework
	Reminders  bool        `json:"reminders"`
}

// OfficeDay is a lesson day and its homework.
type OfficeDay struct {
	Day      string `json:"day"`
	Homework string `json:"homework"` // given | course | paper | skipped | none | waiting
}

// hwWaiting: the lesson's day isn't over yet, so nothing is said.
const hwWaiting = "waiting"

const officeDays = 14

// OfficeGroups lists the groups asked for homework in the last two weeks,
// by branch and name; missingOnly: those with a lesson that had none.
func (s *Service) OfficeGroups(ctx context.Context, sc scope.Offices, office int32, missingOnly bool) ([]OfficeGroup, error) {
	q := s.q()
	from, today, now := s.today().AddDate(0, 0, -officeDays), s.today(), s.now()
	rows, err := q.GroupsWithLessons(ctx, ownhomeworkdb.GroupsWithLessonsParams{FromDay: date(from), ToDay: date(today), AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return nil, err
	}
	rows = slices.DeleteFunc(rows, func(g ownhomeworkdb.GroupsWithLessonsRow) bool {
		return !asked(g.ID, g.Name, g.LearningType) || (office != 0 && g.OfficeID != office)
	})
	ids := make([]int32, len(rows))
	for i, g := range rows {
		ids[i] = g.ID
	}
	peopled, err := q.GroupsWithStudents(ctx, ownhomeworkdb.GroupsWithStudentsParams{Groups: ids, Today: date(today)})
	if err != nil {
		return nil, err
	}
	facts, err := s.gather(ctx, ids, from.AddDate(0, 0, -7))
	if err != nil {
		return nil, err
	}
	var teachers []int32
	for _, f := range facts {
		for _, l := range f.lessons {
			teachers = append(teachers, l.teachers...)
		}
	}
	slices.Sort(teachers)
	names := map[int32]string{}
	ts, err := q.TeacherNames(ctx, slices.Compact(teachers))
	if err != nil {
		return nil, err
	}
	for _, t := range ts {
		names[t.ID] = strings.TrimSpace(t.FirstName + " " + t.LastName)
	}
	out := []OfficeGroup{}
	for _, g := range rows {
		if !slices.Contains(peopled, g.ID) {
			continue
		}
		f := facts[g.ID]
		x := OfficeGroup{ID: g.ID, Name: g.Name, OfficeID: g.OfficeID, OfficeName: g.OfficeName, Teachers: []string{}, Lessons: []OfficeDay{}, Reminders: !g.RemindersOff}
		for i, l := range f.lessons {
			if l.day.Before(from) || l.begin.After(now) {
				continue
			}
			for _, t := range l.teachers {
				if n := names[t]; n != "" && !slices.Contains(x.Teachers, n) {
					x.Teachers = append(x.Teachers, n)
				}
			}
			hw := s.homework(f, i, now)
			if hw == hwNone {
				if l.day.Equal(today) {
					hw = hwWaiting
				} else {
					x.Without++
				}
			}
			x.Lessons = append(x.Lessons, OfficeDay{Day: l.day.Format(time.DateOnly), Homework: hw})
		}
		if len(x.Lessons) > 0 && (!missingOnly || x.Without > 0 || !x.Reminders) {
			out = append(out, x)
		}
	}
	return out, nil
}

// SetReminders switches the reminder off or on for one group.
func (s *Service) SetReminders(ctx context.Context, sc scope.Offices, by string, group int32, on bool) error {
	q := s.q()
	office, err := q.GroupOffice(ctx, group)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !sc.Has(office)) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if on {
		return q.ReminderOn(ctx, group)
	}
	return q.ReminderOff(ctx, ownhomeworkdb.ReminderOffParams{GroupID: group, By: by})
}

// Usage is what a teacher's imports used in a month.
type Usage struct {
	Month     string  `json:"month"` // 2027-01
	TeacherID int32   `json:"teacher_id"`
	Teacher   string  `json:"teacher"`
	Imports   int     `json:"imports"`
	Failed    int     `json:"failed"`
	Pages     int     `json:"pages"`
	Questions int     `json:"questions"`
	TokensIn  int64   `json:"tokens_in"`
	TokensOut int64   `json:"tokens_out"`
	Dollars   float64 `json:"dollars"`
}

// Usage lists them for the last twelve months, latest first, the dearest
// first in each.
func (s *Service) Usage(ctx context.Context) ([]Usage, error) {
	rows, err := s.q().UsageByMonth(ctx, ownhomeworkdb.UsageByMonthParams{Zone: s.loc.String(), Since: stamp(s.monthStart(s.now()).AddDate(0, -11, 0)),
		SinceMonth: date(s.month().AddDate(0, -11, 0))})
	if err != nil {
		return nil, err
	}
	out := make([]Usage, 0, len(rows))
	for _, r := range rows {
		out = append(out, Usage{Month: r.Month.Time.Format("2006-01"), TeacherID: r.TeacherID, Teacher: strings.TrimSpace(r.FirstName + " " + r.LastName),
			Imports: int(r.Imports), Failed: int(r.Failed), Pages: int(r.Pages), Questions: int(r.Questions), TokensIn: r.TokensIn, TokensOut: r.TokensOut,
			Dollars: dollars(r.CostMicro)})
	}
	return out, nil
}

package satresults

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"

	db "github.com/nazacd/makonbook-api/internal/satresults/satresultsdb"
)

// Points (spec 37.7): each subject's score earns its teacher fixed points,
// set in the Results settings; the rating is by points. A score earns the
// points of the highest row at or below it; below the first row it earns
// nothing and doesn't count. The table applies when the statistics are
// read, so changing it changes the past too.

// PointRow is a score and what it earns.
type PointRow struct {
	Score  int     `json:"score"`
	Points float64 `json:"points"`
}

// PointsTable is what scores earn, per subject.
type PointsTable struct {
	English []PointRow `json:"english"`
	Math    []PointRow `json:"math"`
}

func (t PointsTable) rows(s Subject) []PointRow {
	if s == Math {
		return t.Math
	}
	return t.English
}

// Of is what a score earns in a subject.
func (t PointsTable) Of(s Subject, score int) float64 {
	p := 0.0
	for _, r := range t.rows(s) {
		if score >= r.Score {
			p = r.Points
		}
	}
	return p
}

// Thresholds are each subject's first score: the least that counts.
func (t PointsTable) Thresholds() Thresholds {
	first := func(rows []PointRow) int {
		if len(rows) == 0 {
			return 800
		}
		return rows[0].Score
	}
	return Thresholds{Math: first(t.Math), English: first(t.English)}
}

// check says what is wrong with a table, if anything: scores 200 to 800 in
// tens, each higher than the one before, points above 0 with at most two
// decimals, at least one row a subject.
func (t PointsTable) check() error {
	for _, s := range Subjects {
		rows := t.rows(s)
		name := "Reading and Writing"
		if s == Math {
			name = "Math"
		}
		if len(rows) == 0 {
			return &InputError{name + " needs at least one score that earns points"}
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
			if !(r.Points > 0) || r.Points > 1000 || math.Abs(r.Points*100-math.Round(r.Points*100)) > 1e-9 {
				return &InputError{fmt.Sprintf("%s %d: points are above 0, with two decimals at most", name, r.Score)}
			}
		}
	}
	return nil
}

// pointsOf reads the settings' table; a table that doesn't read falls back
// to the thresholds, a point a score.
func pointsOf(set db.SettingsRow) PointsTable {
	var t PointsTable
	if err := json.Unmarshal(set.Points, &t); err == nil && t.check() == nil {
		return t
	}
	return PointsTable{English: []PointRow{{int(set.EnglishMin), 1}}, Math: []PointRow{{int(set.MathMin), 1}}}
}

// roundPoints keeps two decimals, as the table has them.
func roundPoints(p float64) float64 { return math.Round(p*100) / 100 }

// shareOf is a share's part of what a subject earns now (spec 37.8): the
// points typed, of all the subject's shares typed, of full. With the table
// as it was when the subject was split, that is what was typed; a change
// of the table keeps the proportions. A credit that isn't split (sum 0)
// has it all.
func shareOf(share, sum, full float64) float64 {
	if sum <= 0 {
		return full
	}
	return full * share / sum
}

// fmtPoints writes points as people read them: 2.5, 4, 1.25.
func fmtPoints(p float64) string { return strconv.FormatFloat(roundPoints(p), 'f', -1, 64) }

// SavePoints replaces the points table (and with it the thresholds).
func (s *Service) SavePoints(ctx context.Context, t PointsTable, by string) (Settings, error) {
	for _, rows := range [][]PointRow{t.English, t.Math} {
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].Score < rows[j].Score })
	}
	if err := t.check(); err != nil {
		return Settings{}, err
	}
	for _, rows := range [][]PointRow{t.English, t.Math} {
		for i := range rows {
			rows[i].Points = roundPoints(rows[i].Points)
		}
	}
	raw, err := json.Marshal(t)
	if err != nil {
		return Settings{}, err
	}
	th := t.Thresholds()
	err = db.New(s.pool).SavePoints(ctx, db.SavePointsParams{Points: raw, MathMin: int16(th.Math), EnglishMin: int16(th.English), //nolint:gosec // 200 to 800, checked
		UpdatedBy: by})
	if err != nil {
		return Settings{}, err
	}
	return s.Settings(ctx)
}

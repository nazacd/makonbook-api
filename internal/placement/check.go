// Package placement runs the school and online placement tests.
// Keep the versioned banks and staircase scoring in sync with mobile/src/lib/scoring.ts.
package placement

import (
	"embed"
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

//go:embed math.json english.json online_math.json online_english.json
var files embed.FS

type question struct {
	ID          int               `json:"id"`
	Level       string            `json:"level"`
	Question    string            `json:"question"`
	Content     json.RawMessage   `json:"content"`
	Options     map[string]string `json:"options"`
	Correct     any               `json:"correct,omitempty"`
	Explanation string            `json:"explanation,omitempty"`
}

func loadBank(subject, version string) []question {
	if subject != "math" && subject != "english" {
		return nil
	}
	name := subject
	if version == "online1" {
		name = "online_" + subject
	}
	data, err := files.ReadFile(name + ".json")
	if err != nil {
		panic(err)
	}
	var sets map[string][]question
	if err = json.Unmarshal(data, &sets); err != nil {
		panic(err)
	}
	return sets[subject]
}

func number(raw string) float64 {
	a, b, fraction := strings.Cut(strings.TrimSpace(raw), "/")
	n, err := strconv.ParseFloat(a, 64)
	if err != nil {
		return math.NaN()
	}
	if fraction {
		d, err := strconv.ParseFloat(b, 64)
		if err != nil || d <= 0 || math.Trunc(d) != d || math.Trunc(n) != n {
			return math.NaN()
		}
		n /= d
	}
	return n
}
func (q question) right(answer string) bool {
	if q.Options != nil {
		return answer == q.Correct
	}
	v, ok := q.Correct.(float64)
	if !ok {
		v = number(q.Correct.(string))
	}
	return math.Abs(number(answer)-v) < 0.001
}
func grade(bank []question, answers map[int]string) (int, string) {
	var total, correct [3]float64
	for _, q := range bank {
		i := map[string]int{"easy": 0, "medium": 1, "hard": 2}[q.Level]
		total[i]++
		if q.right(answers[q.ID]) {
			correct[i]++
		}
	}
	return estimate(total, correct)
}
func estimate(n, c [3]float64) (int, string) {
	level, lo, hi := "foundation", 200, 490
	if c[0] >= .75*n[0] {
		level, lo, hi = "pre-sat", 500, 690
		if c[1] >= .6*n[1] && c[2] >= .4*n[2] {
			level, lo, hi = "advanced", 700, 800
		}
	}
	size := n[0] + 2*n[1] + 3*n[2]
	share := (c[0] + 2*c[1] + 3*c[2]) / size
	bars := (.75*n[0] + 2*.6*n[1] + 3*.4*n[2]) / size
	door := (.75*n[0]/size + bars) / 2
	var raw float64
	switch {
	case share <= door:
		raw = 200 + 300*share/door
	case share <= bars:
		raw = 500 + 200*(share-door)/(bars-door)
	default:
		raw = 700 + 100*(share-bars)/(1-bars)
	}
	return max(lo, min(hi, int(math.Round(raw/10))*10)), level
}

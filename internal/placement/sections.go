package placement

import (
	"strings"
	"time"
)

// IDs are the original printed numbers. Keep the stored version stable for reviews.
func calculator(version, subject string, id int) bool {
	if subject != "math" {
		return false
	}
	switch version {
	case "online1":
		switch id {
		case 7, 8, 14, 18, 20, 22, 24, 26, 28, 34:
			return true
		}
	case "school1":
		switch id {
		case 26, 28, 31, 32, 33, 37, 41, 42, 45, 46, 48, 49:
			return true
		}
	}
	return false
}

func minutes(version, subject string) int {
	if version == "online1" && subject == "english" {
		return 32
	}
	return 60
}

func section(version, subject string, second bool, started time.Time) map[string]any {
	qs := loadBank(subject, version)
	items := make([]question, 0, len(qs))
	for _, q := range qs {
		if calculator(version, subject, q.ID) != second {
			continue
		}
		q.Correct = nil
		q.Explanation = ""
		items = append(items, q)
	}
	return map[string]any{"questions": items, "total": len(qs), "calculator": second, "hasNext": !second && len(items) < len(qs), "remaining": max(int64(0), time.Until(started.Add(time.Duration(minutes(version, subject))*time.Minute)).Milliseconds())}
}

type tally struct {
	Total   int `json:"total"`
	Correct int `json:"correct"`
	Blank   int `json:"blank"`
}
type breakdown struct {
	First  tally            `json:"first"`
	Second tally            `json:"second"`
	Topics map[string]tally `json:"topics"`
}

func topic(version, subject string, id int) string {
	if version == "online1" {
		if subject == "english" {
			switch {
			case id <= 7:
				return "Craft and structure"
			case id <= 14:
				return "Information and ideas"
			case id <= 20:
				return "Standard English"
			default:
				return "Expression of ideas"
			}
		}
		switch {
		case id <= 10:
			return "Algebra"
		case id <= 16:
			return "Advanced math"
		case id <= 30:
			return "Problem solving and data"
		default:
			return "Geometry and trigonometry"
		}
	}
	if subject == "english" {
		switch {
		case id <= 15:
			return "Sentence structure"
		case id <= 28:
			return "Standard English"
		case id <= 33:
			return "Expression of ideas"
		default:
			return "Reading comprehension"
		}
	}
	switch {
	case id <= 8 || id == 17 || id == 18 || id == 21:
		return "Numbers and operations"
	case id >= 37 && id <= 40 || id == 45 || id == 46:
		return "Functions and graphs"
	case id >= 41 && id != 44 || id == 19:
		return "Problem solving and data"
	default:
		return "Algebra"
	}
}
func (t tally) add(answer string, correct bool) tally {
	t.Total++
	if strings.TrimSpace(answer) == "" {
		t.Blank++
	} else if correct {
		t.Correct++
	}
	return t
}

func evaluate(version, subject string, answers map[int]string) (*int, string, breakdown) {
	qs := loadBank(subject, version)
	b := breakdown{Topics: map[string]tally{}}
	for _, q := range qs {
		v := answers[q.ID]
		ok := q.right(v)
		if calculator(version, subject, q.ID) {
			b.Second = b.Second.add(v, ok)
		} else {
			b.First = b.First.add(v, ok)
		}
		if k := topic(version, subject, q.ID); k != "" {
			b.Topics[k] = b.Topics[k].add(v, ok)
		}
	}
	if version != "online1" {
		score, level := grade(qs, answers)
		return &score, level, b
	}
	// Printed conversion tables, with 18 Math answers corrected from 539 to 530.
	first := 14
	scores := []int{500, 510, 520, 520, 530, 540, 550, 560, 570, 580, 580, 590, 600, 610, 630, 640, 650, 660, 680, 690, 700, 710, 730, 740, 750}
	if subject == "english" {
		first = 10
		scores = []int{500, 520, 530, 540, 560, 570, 580, 590, 600, 610, 620, 630, 640, 660, 670, 680, 690, 700}
	}
	n := b.First.Correct + b.Second.Correct
	if n < first {
		return nil, "foundation", b
	}
	score := scores[n-first]
	level := "pre-sat"
	if score >= 700 {
		level = "advanced"
	}
	return &score, level, b
}

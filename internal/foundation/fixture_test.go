package foundation

import (
	"encoding/json"
	"fmt"
	"strings"
)

// fixture is a made-up course package (the real one is never committed):
// two units of two lessons, each lesson one step with a worked example and
// a "your turn" exercise, practice lists, a checkpoint per unit, one test.
// Every exercise is "n + n" with the answer 2n, typed as a number (marked
// by the API's fast path), except class work, typed as an expression (marked
// by the marker). Lesson 1 also has two more exercises of its set (its pool:
// retakes and extra practice) and one a person marks (in its extra homework).
func fixture() *Package {
	p := &Package{
		Schema: PackageSchema,
		Built:  Built{Commit: strings.Repeat("a", 40), CommitDate: "2026-12-16T10:00:00+00:00", Tool: "test"},
		Hash:   strings.Repeat("1", 64),
		Course: CourseInfo{ID: "m-f", Subject: "math", Level: "foundation", Title: "Foundation Math", Weeks: 2,
			LessonsPerWeek: 2, Books: []string{"Book One"}, Lessons: 4, Units: 2, Minutes: 480, Exercises: 0},
		Countries: []Country{{ID: "uzbekistan", Name: "Uzbekistan", Units: []string{"u-1"}},
			{ID: "atlantis", Name: "Atlantis", Units: []string{"u-2"}}},
		Sets:    map[string]json.RawMessage{},
		Items:   map[string]Item{},
		Figures: map[string]string{"figures/lessons/l-1-a.svg": `<svg xmlns="http://www.w3.org/2000/svg"/>`},
		Macros:  map[string]string{`\hla`: `\textcolor{2f5fd0}{#1}`},
	}
	n := 0
	item := func(lesson string, step int) string {
		n++
		id := fmt.Sprintf("B1-01-%04d", n)
		fast := fmt.Sprint(2 * n)
		p.Items[id] = Item{
			ItemStudent: ItemStudent{ID: id, Set: "B1-01-S01", Number: n, Page: 1, Difficulty: "easy", Check: "auto",
				Problem: fmt.Sprintf(`\(%d + %d\)`, n, n), Lesson: lesson, Step: step,
				Form: "value", Input: &Input{Parts: []InputPart{{Kind: "number"}}}},
			Answer: fmt.Sprintf(`\(%d\)`, 2*n), Note: "note " + id,
			Sym:  json.RawMessage(fmt.Sprintf(`{"task":"value","answer":"%d"}`, 2*n)),
			Fast: []*string{&fast},
		}
		return id
	}
	expression := func(id string) string { // marked by the marker
		it := p.Items[id]
		it.Form, it.Input, it.Fast = "expand", &Input{Parts: []InputPart{{Kind: "expression", Vars: []string{"x"}}}}, nil
		p.Items[id] = it
		return id
	}
	p.Sets["B1-01-S01"] = json.RawMessage(`{"id":"B1-01-S01","instruction":"Add.","instruction_ru":"Сложите.","answer_form":"value"}`)
	for u := 1; u <= 2; u++ {
		unit := Unit{ID: fmt.Sprintf("u-%d", u), Number: u, Week: u, Month: 1, Book: "Book One", Title: fmt.Sprintf("Unit %d", u),
			Summary: "A unit.", Stop: Stop{University: "Example University", City: "Example", Country: "Atlantis"}}
		if u == 2 {
			unit.Stop.University = "The Harbour Institute"
		}
		for k := 1; k <= 2; k++ {
			num := (u-1)*2 + k
			id := fmt.Sprintf("l-%d", num)
			ex, try := item(id, 1), item(id, 1)
			content := fmt.Sprintf(`{"relations":"identities","intro":{"title":"Hello","body":["Start."]},"vocabulary":[],`+
				`"steps":[{"blocks":[{"type":"example","item":%q,"lines":[{"do":"Add the numbers.","math":"\\(2\\)","why":"One and one."}]},{"type":"try","items":[{"item":%q}]}]}],`+
				`"summary":{"rules":[],"points":["Done."]}}`, ex, try)
			if num == 1 {
				content = strings.Replace(content, `"blocks":[`, `"blocks":[{"type":"figure","src":"figures/lessons/l-1-a.svg","alt":"A"},`, 1)
			}
			l := Lesson{ID: id, Number: num, Unit: unit.ID, Week: u, Title: fmt.Sprintf("Lesson %d", num), Minutes: 120, Pace: "medium",
				Status: "final", SATSkills: []string{}, Prerequisites: []string{}, Objectives: []string{"Students can add."},
				Steps:   []Step{{Title: "Add", Sets: []SetRange{{ID: "B1-01-S01", From: 1, To: 99}}, Examples: []string{ex}, Try: []string{try}}},
				Content: json.RawMessage(content),
				Reveal:  map[string]json.RawMessage{try: json.RawMessage(`{"hint":"Count.","solution":[{"math":"\\(2\\)"}]}`)},
				Teacher: json.RawMessage(`{"timing":[{"part":"warm-up","minutes":120}],"board":["Write it."]}`),
				Practice: Practice{WarmUp: []string{}, Classwork: []string{expression(item(id, 1))}, HomeworkCore: []string{item(id, 1)},
					HomeworkExtra: []string{}, LevelCheck: Check{Items: []string{item(id, 1)}, Pass: 0.8}},
			}
			p.Lessons = append(p.Lessons, l)
			unit.Lessons = append(unit.Lessons, id)
		}
		unit.Checkpoint = Check{Items: []string{item("", 0)}, Pass: 0.8}
		p.Units = append(p.Units, unit)
	}
	p.Tests = []Test{{ID: "t-1", Month: 1, Book: "Book One", AfterLesson: "l-4", Items: []string{item("", 0)}, Pass: 0.8}}
	n = 100
	item("l-1", 1)
	item("l-1", 1)
	self := item("l-1", 1)
	it := p.Items[self]
	it.Check, it.Form, it.Input, it.Fast, it.Sym = "teacher", "", &Input{Parts: []InputPart{{Kind: KindSelf}}}, nil, nil
	it.Answer = "Draw it."
	p.Items[self] = it
	p.Lessons[0].Practice.HomeworkExtra = []string{self}
	p.Course.Exercises = len(p.Items)
	return p
}

// preSAT is a second made-up course, Pre-SAT Math, from the same lessons
// (its own version and ids in the API), with a multiple choice exercise
// about a reading passage and a grid-in exercise in lesson 1's extra
// homework (both marked in Go).
func preSAT() *Package {
	p := fixture()
	p.Hash = strings.Repeat("4", 64)
	p.Course.ID, p.Course.Level, p.Course.Title = "m-p", "pre-sat", "Pre-SAT Math"
	p.Passages = map[string]json.RawMessage{
		"P-01": json.RawMessage(`{"id":"P-01","title":"A walk","text":"Ann walks 3 km each day."}`),
	}
	p.Items["B1-01-0201"] = Item{
		ItemStudent: ItemStudent{ID: "B1-01-0201", Set: "B1-01-S01", Number: 201, Page: 2, Difficulty: "easy", Check: "auto",
			Problem: "How far does Ann walk in two days?", Lesson: "l-1", Step: 1, Passage: "P-01",
			Input:   &Input{Parts: []InputPart{{Kind: KindMCQ}}},
			Choices: []Choice{{Letter: "A", Text: `\(3\) km`}, {Letter: "B", Text: `\(5\) km`}, {Letter: "C", Text: `\(6\) km`}}},
		Answer: "C", Key: "C",
	}
	p.Items["B1-01-0202"] = Item{
		ItemStudent: ItemStudent{ID: "B1-01-0202", Set: "B1-01-S01", Number: 202, Page: 2, Difficulty: "easy", Check: "auto",
			Problem: `Solve \(2x = 7\).`, Lesson: "l-1", Step: 1, Input: &Input{Parts: []InputPart{{Kind: KindGridIn}}}},
		Answer: `\(\frac{7}{2}\)`, Accepted: []string{"7/2", "3.5"},
	}
	p.Lessons[0].Practice.HomeworkExtra = append(p.Lessons[0].Practice.HomeworkExtra, "B1-01-0201", "B1-01-0202")
	p.Course.Exercises = len(p.Items)
	return p
}

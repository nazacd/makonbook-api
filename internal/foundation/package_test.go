package foundation

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestValidate(t *testing.T) {
	final := ImportOptions{MinStatus: "final"}
	if problems := fixture().Validate(final); len(problems) > 0 {
		t.Fatalf("the fixture: %v", problems)
	}
	data, err := json.Marshal(fixture())
	if err != nil {
		t.Fatal(err)
	}
	if p, err := ParsePackage(data); err != nil || len(p.Validate(final)) > 0 {
		t.Fatalf("the fixture after a round trip: %v %v", err, p.Validate(final))
	}
	cases := map[string]struct {
		change func(p *Package)
		opts   ImportOptions
		want   string
	}{
		"wrong schema":       {func(p *Package) { p.Schema = "satmakon.package/0" }, final, "schema is"},
		"no hash":            {func(p *Package) { p.Hash = "" }, final, "hash is missing"},
		"dirty":              {func(p *Package) { p.Built.Dirty = true }, final, "uncommitted changes"},
		"dirty allowed":      {func(p *Package) { p.Built.Dirty = true }, ImportOptions{MinStatus: "final", AllowDirty: true}, ""},
		"status below":       {func(p *Package) { p.Lessons[2].Status = "review" }, final, `status "review" is below "final"`},
		"status allowed":     {func(p *Package) { p.Lessons[2].Status = "review" }, ImportOptions{MinStatus: "review"}, ""},
		"unknown status":     {func(p *Package) { p.Lessons[0].Status = "done" }, final, "unknown status"},
		"lesson numbers":     {func(p *Package) { p.Lessons[1].Number = 5 }, final, "expected 2"},
		"missing item":       {func(p *Package) { p.Lessons[0].Practice.Classwork[0] = "B1-99-9999" }, final, "B1-99-9999 is not in the package"},
		"missing checkpoint": {func(p *Package) { p.Units[1].Checkpoint.Items = append(p.Units[1].Checkpoint.Items, "X") }, final, "checkpoint: item X"},
		"missing test item":  {func(p *Package) { p.Tests[0].Items[0] = "Y" }, final, "test t-1: item Y"},
		"bad pass mark":      {func(p *Package) { p.Lessons[0].Practice.LevelCheck.Pass = 80 }, final, "pass mark 80"},
		"no level check":     {func(p *Package) { p.Lessons[0].Practice.LevelCheck.Items = nil }, final, "no level check"},
		"reveal not a try":   {func(p *Package) { p.Lessons[0].Reveal["B1-01-0003"] = json.RawMessage(`{}`) }, final, "not a 'your turn' item"},
		"figure missing":     {func(p *Package) { delete(p.Figures, "figures/lessons/l-1-a.svg") }, final, "figure figures/lessons/l-1-a.svg"},
		"route order": {func(p *Package) {
			p.Countries[0].Units, p.Countries[1].Units = p.Countries[1].Units, p.Countries[0].Units
		}, final, "countries must list"},
		"lesson in no unit":    {func(p *Package) { p.Units[1].Lessons = p.Units[1].Lessons[:1] }, final, "lesson l-4 is in no unit"},
		"wrong unit of lesson": {func(p *Package) { p.Lessons[0].Unit = "u-2" }, final, "says its unit is u-2"},
		"item without set":     {func(p *Package) { it := p.Items["B1-01-0001"]; it.Set = "Z"; p.Items["B1-01-0001"] = it }, final, "set Z"},
		"test after nothing":   {func(p *Package) { p.Tests[0].AfterLesson = "l-9" }, final, "lesson l-9"},
		"unknown form":         {func(p *Package) { item(p, "B1-01-0001", func(it *Item) { it.Form = "nice" }) }, final, `unknown form "nice"`},
		"unknown set form":     {func(p *Package) { p.Sets["B1-01-S01"] = json.RawMessage(`{"answer_form":"nice"}`) }, final, `set B1-01-S01: unknown answer_form`},
		"unknown kind": {func(p *Package) {
			item(p, "B1-01-0001", func(it *Item) { it.Input.Parts[0].Kind = "essay" })
		}, final, `unknown input kind "essay"`},
		"parts and checks": {func(p *Package) {
			item(p, "B1-01-0001", func(it *Item) { it.Sym = json.RawMessage(`[{"task":"value"},{"task":"value"}]`) })
		}, final, "input has 1 part(s), the machine check 2"},
		"two parts": {func(p *Package) {
			item(p, "B1-01-0001", func(it *Item) {
				it.Sym = json.RawMessage(`[{"task":"value"},{"task":"value"}]`)
				it.Input = &Input{Parts: []InputPart{{Kind: "number", Label: "a"}, {Kind: "number", Label: "b"}}}
				it.Fast = []*string{nil, nil}
			})
		}, final, ""},
		"self on a machine item": {func(p *Package) {
			item(p, "B1-01-0001", func(it *Item) { it.Input.Parts[0].Kind = KindSelf })
		}, final, "a self part on an item the machine marks"},
		"teacher item not self": {func(p *Package) {
			item(p, "B1-01-0001", func(it *Item) { it.Check = "teacher" })
		}, final, "must have one self part"},
		"no form": {func(p *Package) { item(p, "B1-01-0001", func(it *Item) { it.Form = "" }) }, final, "input without a form"},
		"fast count": {func(p *Package) {
			item(p, "B1-01-0001", func(it *Item) { it.Fast = append(it.Fast, nil) })
		}, final, "fast has 2 entries for 1 part(s)"},
		"fast not rational": {func(p *Package) {
			x := "sqrt(2)"
			item(p, "B1-01-0001", func(it *Item) { it.Fast = []*string{&x} })
		}, final, `fast value "sqrt(2)" is not a rational`},
		"an old package": {func(p *Package) {
			for id := range p.Items {
				item(p, id, func(it *Item) { it.Form, it.Input, it.Fast = "", nil, nil })
			}
			p.Sets["B1-01-S01"] = json.RawMessage(`{"id":"B1-01-S01"}`)
		}, final, ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p := fixture()
			c.change(p)
			problems := strings.Join(p.Validate(c.opts), "\n")
			if c.want == "" && problems != "" {
				t.Errorf("unexpected problems: %s", problems)
			}
			if c.want != "" && !strings.Contains(problems, c.want) {
				t.Errorf("want %q in:\n%s", c.want, problems)
			}
		})
	}
}

func item(p *Package, id string, change func(*Item)) {
	it := p.Items[id]
	if it.Input != nil {
		in := *it.Input
		in.Parts = append([]InputPart(nil), in.Parts...)
		it.Input = &in
	}
	change(&it)
	p.Items[id] = it
}

func TestFigureRefs(t *testing.T) {
	got := figureRefs(json.RawMessage(`{"steps":[{"blocks":[{"type":"figure","src":"b.svg"},{"type":"text","body":[]},` +
		`{"type":"figure","src":"a.svg"},{"type":"figure","src":"b.svg"}]}]}`))
	if strings.Join(got, ",") != "a.svg,b.svg" {
		t.Errorf("figureRefs: %v", got)
	}
}

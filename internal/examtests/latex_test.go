package examtests

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nazacd/makonbook-api/internal/platform/typeset"
)

func TestLatexOf(t *testing.T) {
	figs := FigureFiles{"fig:f1": "f1.pdf"}
	for _, c := range []struct{ in, want string }{
		{`Plain & simple 50% #1 $5`, `Plain \& simple 50\% \#1 \$5\par`},
		{`If \(x^2 = 9\), what is \(x\)?`, `If \(x^2 = 9\), what is \(x\)?\par`},
		{`**Bold** and *italic* and <u>under</u>`, `\textbf{Bold} and \textit{italic} and \underline{under}\par`},
		{"one\ntwo\n\nthree", "one two\\par\nthree\\par"},
		{"- a\n- b", "\\begin{itemize}[leftmargin=1.2em,itemsep=1pt,topsep=2pt]\n\\item a\n\\item b\n\\end{itemize}"},
		{`The ______ is`, `The \rule[-0.3ex]{3em}{0.4pt} is\par`},
		{`5 × 3 − 2 ≤ π`, `5 \(\times\) 3 \(-\) 2 \(\le\) \(\pi\)\par`},
		{`\(\input{/etc/passwd}\)`, `\(\text{[formula removed]}\)\par`},
		{`\(\csname x\endcsname\)`, `\(\text{[formula removed]}\)\par`},
		{`\( 3×4 \)`, `\( 3\times 4 \)\par`},
		{`a < b > c ~ d \ e { }`, `a \textless{} b \textgreater{} c \textasciitilde{} d \textbackslash{} e \{ \}\par`},
		{`![A line](fig:f1)`, "\\par\\begin{center}\\includegraphics[max width=\\linewidth,max height=7cm]{f1.pdf}\\end{center}\n\\par"},
		{`![Gone](fig:f2)`, `[figure missing]\par`},
		{`unclosed \(x`, `unclosed \textbackslash{}(x\par`},
	} {
		if got := latexOf(c.in, figs); got != c.want {
			t.Errorf("latexOf(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
	tbl := latexOf("| x | y |\n|---|---|\n| 1 | 2 |", figs)
	if !strings.Contains(tbl, `\begin{tabular}{|c|c|}`) || !strings.Contains(tbl, `\textbf{x} & \textbf{y}`) || !strings.Contains(tbl, `1 & 2`) {
		t.Errorf("table: %s", tbl)
	}
}

func sampleDoc() Doc {
	str := func(s string) *string { return &s }
	passage := "The committee's report, released in March, argued that the city's oldest bridges needed ______ attention: " +
		"three of them had not been inspected in a decade."
	return Doc{
		Code: "T001", Title: "Mid-term exam, sample", Subject: "math", Stamp: "a1b2c3d4",
		Modules: []Module{{Title: "Module 1", Minutes: 35}, {Title: "Module 2", Minutes: 35}},
		Figs:    map[int]FigureFiles{2: {"fig:f1": "f1.pdf"}},
		Qs: []Question{
			{Number: 1, Module: 1, Type: "mcq", Stem: `If \(3x + 5 = 20\), what is the value of \(x\)?`,
				Choices: map[string]string{"A": `\(3\)`, "B": `\(5\)`, "C": `\(15\)`, "D": `\(25\)`}, Correct: str("B"),
				Explanation: `Subtract 5 from both sides: \(3x = 15\), so \(x = 5\).`, Skill: "Linear equations in one variable", Difficulty: str("easy")},
			{Number: 2, Module: 1, Type: "grid_in", Stem: "The line in the figure passes through the origin. What is its slope?\n\n![A line through the origin](fig:f1)",
				Accepted: []string{"5/2", "2.5"}, Explanation: `It rises 5 for every 2 across: \(\frac{5}{2}\).`},
			{Number: 3, Module: 1, Type: "mcq", Passage: str(passage), Stem: "Which choice completes the text so that it conforms to the conventions of Standard English?",
				Choices: map[string]string{"A": "urgent", "B": "urgently", "C": "urgency", "D": "more urgent"}, Correct: str("A")},
			{Number: 4, Module: 2, Type: "mcq", Stem: "The table shows the number of books read.\n\n| Month | Books |\n|---|---|\n| March | 12 |\n| April | 15 |\n\nHow many more books were read in April?",
				Choices: map[string]string{"A": "2", "B": "3", "C": "12", "D": "27"}, Correct: str("B")},
			{Number: 5, Module: 2, Type: "grid_in", Stem: `What is the value of \(\sqrt{49} + 2^3\)?`, Accepted: []string{"15"}},
		},
	}
}

// TestCompile builds the sample's booklet and key in a running typesetter
// (TYPESETTER_URL) and leaves the PDFs in EXAMTESTS_OUT, to look at.
func TestCompile(t *testing.T) {
	url, out := os.Getenv("TYPESETTER_URL"), os.Getenv("EXAMTESTS_OUT")
	if url == "" || out == "" {
		t.Skip("TYPESETTER_URL and EXAMTESTS_OUT not set")
	}
	c := &typeset.Client{URL: url}
	fig := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 200 200"><line x1="20" y1="180" x2="180" y2="180" stroke="black"/><line x1="20" y1="180" x2="20" y2="20" stroke="black"/><line x1="20" y1="180" x2="100" y2="20" stroke="black" stroke-width="2"/></svg>`)
	d := sampleDoc()
	for i := 6; i <= 44; i++ { // a full module's worth, to see the sheet
		q := Question{Number: i, Module: 2, Type: "mcq", Stem: "Filler question.", Choices: map[string]string{"A": "1", "B": "2", "C": "3", "D": "4"}}
		if i%5 == 0 {
			q = Question{Number: i, Module: 2, Type: "grid_in", Stem: "Filler question.", Accepted: []string{"1"}}
		}
		d.Qs = append(d.Qs, q)
	}
	for name, tex := range map[string]string{"booklet": Booklet(d), "key": Key(d)} {
		files := map[string][]byte{name + ".tex": []byte(tex), "shield.svg": shieldSVG, "f1.svg": fig}
		pdf, err := c.Compile(context.Background(), name+".tex", files)
		if err != nil {
			var ce *typeset.CompileError
			if ok := asCompile(err, &ce); ok {
				t.Fatalf("%s: %v\n%s", name, err, ce.Log)
			}
			t.Fatalf("%s: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(out, name+".pdf"), pdf, 0o644); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(out, name+".tex"), []byte(tex), 0o644)
	}
}

func asCompile(err error, target **typeset.CompileError) bool {
	return errors.As(err, target)
}

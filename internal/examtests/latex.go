package examtests

import (
	_ "embed"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The library's text is the practice bank's content format (practice/content.go):
// paragraphs, \( \) and \[ \] math, *italic*, **bold**, <u>underline</u>,
// "- " lists, pipe tables and ![alt](fig:name) figures (r2:key for the bank's).
// This file turns it into LaTeX for pdflatex, and lays out the booklet, its
// answer sheet and the key. Text outside math is escaped; math goes as it is,
// minus the commands that could reach outside the page (the typesetter has
// nothing to reach, but a test shouldn't try).

//go:embed shield.svg
var shieldSVG []byte

var (
	imageRE   = regexp.MustCompile(`!\[([^\]]*)\]\(([^)\s]*)\)`)
	tableSep  = regexp.MustCompile(`^\s*\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)*\|?\s*$`)
	blankRun  = regexp.MustCompile(`_{3,}`)
	forbidden = regexp.MustCompile(`\\(input|include|openin|openout|read|write|immediate|catcode|def|edef|gdef|xdef|let|csname|expandafter|newcommand|renewcommand|providecommand|usepackage|RequirePackage|special|directlua|loop|includegraphics|verb|url|href|jobname|endinput|end\s*\{\s*document|begin\s*\{\s*document|documentclass|lowercase|uppercase|scantokens|pdf[a-z]*|output|everypar|shipout|afterassignment|futurelet|aftergroup)\b`)
)

// unicodeText are characters pdflatex's utf8 input doesn't know, as text.
var unicodeText = map[rune]string{
	'×': `\(\times\)`, '÷': `\(\div\)`, '−': `\(-\)`, '≤': `\(\le\)`, '≥': `\(\ge\)`, '≠': `\(\ne\)`,
	'≈': `\(\approx\)`, '±': `\(\pm\)`, 'π': `\(\pi\)`, '°': `\(^\circ\)`, '√': `\(\surd\)`, '∠': `\(\angle\)`,
	'△': `\(\triangle\)`, '∥': `\(\parallel\)`, '⊥': `\(\perp\)`, '→': `\(\rightarrow\)`, '←': `\(\leftarrow\)`,
	'∞': `\(\infty\)`, 'θ': `\(\theta\)`, 'α': `\(\alpha\)`, 'β': `\(\beta\)`, 'μ': `\(\mu\)`, 'Δ': `\(\Delta\)`,
	'²': `\(^2\)`, '³': `\(^3\)`, '½': `\(\frac12\)`, '¼': `\(\frac14\)`, '¾': `\(\frac34\)`, '•': `\(\bullet\)`,
	'≅': `\(\cong\)`, '∼': `\(\sim\)`, '·': `\(\cdot\)`, '′': `\('\)`, '″': `\(''\)`, '\u00a0': `~`,
	'\u2009': `\,`, '\u202f': `\,`, '\u200b': ``, '\ufeff': ``,
}

// unicodeMath are the same in math.
var unicodeMath = map[rune]string{
	'×': `\times `, '÷': `\div `, '−': `-`, '≤': `\le `, '≥': `\ge `, '≠': `\ne `, '≈': `\approx `, '±': `\pm `,
	'π': `\pi `, '°': `^\circ `, '√': `\surd `, '∠': `\angle `, '△': `\triangle `, '∥': `\parallel `, '⊥': `\perp `,
	'→': `\rightarrow `, '∞': `\infty `, 'θ': `\theta `, 'α': `\alpha `, 'β': `\beta `, 'μ': `\mu `, 'Δ': `\Delta `,
	'²': `^2`, '³': `^3`, '·': `\cdot `, '′': `'`, '≅': `\cong `, '∼': `\sim `, '\u00a0': ` `,
}

// FigureFiles maps a figure's reference (fig:name or r2:key, as the text has
// it) to the file name the LaTeX includes (an SVG's PDF, a PNG…).
type FigureFiles map[string]string

// latexOf turns one text field into LaTeX.
func latexOf(text string, figs FigureFiles) string {
	var b strings.Builder
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var para []string
	flush := func() {
		if len(para) > 0 {
			b.WriteString(inline(strings.Join(para, " "), figs))
			b.WriteString("\\par\n")
			para = nil
		}
	}
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		switch {
		case line == "":
			flush()
		case strings.HasPrefix(line, "- "):
			flush()
			b.WriteString("\\begin{itemize}[leftmargin=1.2em,itemsep=1pt,topsep=2pt]\n")
			for ; i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), "- "); i++ {
				b.WriteString("\\item " + inline(strings.TrimPrefix(strings.TrimSpace(lines[i]), "- "), figs) + "\n")
			}
			i--
			b.WriteString("\\end{itemize}\n")
		case strings.HasPrefix(line, "|") && i+1 < len(lines) && tableSep.MatchString(lines[i+1]):
			flush()
			var rows [][]string
			rows = append(rows, cells(line))
			for i += 2; i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), "|"); i++ {
				rows = append(rows, cells(strings.TrimSpace(lines[i])))
			}
			i--
			b.WriteString(table(rows, figs))
		default:
			para = append(para, line)
		}
	}
	flush()
	return strings.TrimSuffix(b.String(), "\n")
}

func cells(line string) []string {
	line = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(line), "|"), "|")
	parts := strings.Split(line, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func table(rows [][]string, figs FigureFiles) string {
	cols := 0
	for _, r := range rows {
		cols = max(cols, len(r))
	}
	if cols == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\\begin{center}\\begin{adjustbox}{max width=\\linewidth}\\begin{tabular}{|" + strings.Repeat("c|", cols) + "}\\hline\n")
	for i, r := range rows {
		for j := 0; j < cols; j++ {
			if j > 0 {
				b.WriteString(" & ")
			}
			if j < len(r) {
				cell := inline(r[j], figs)
				if i == 0 {
					cell = "\\textbf{" + cell + "}"
				}
				b.WriteString(cell)
			}
		}
		b.WriteString(" \\\\\\hline\n")
	}
	b.WriteString("\\end{tabular}\\end{adjustbox}\\end{center}\n")
	return b.String()
}

// inline converts a paragraph: math as it is, the rest escaped, with bold,
// italic, underline and figures.
func inline(s string, figs FigureFiles) string {
	var b strings.Builder
	for len(s) > 0 {
		open := -1
		var closeTok string
		for i := 0; i+1 < len(s); i++ {
			if s[i] == '\\' && (s[i+1] == '(' || s[i+1] == '[') {
				open = i
				closeTok = `\)`
				if s[i+1] == '[' {
					closeTok = `\]`
				}
				break
			}
		}
		if open < 0 {
			b.WriteString(prose(s, figs))
			break
		}
		b.WriteString(prose(s[:open], figs))
		rest := s[open+2:]
		end := strings.Index(rest, closeTok)
		if end < 0 { // unclosed: treat as text
			b.WriteString(prose(s[open:], figs))
			break
		}
		b.WriteString(s[open:open+2] + formula(rest[:end]) + closeTok)
		s = rest[end+2:]
	}
	return b.String()
}

// formula keeps a formula, without commands that reach outside the page and
// with the Unicode pdflatex doesn't read in math.
func formula(m string) string {
	if forbidden.MatchString(m) {
		return `\text{[formula removed]}`
	}
	var b strings.Builder
	for _, r := range m {
		if rep, ok := unicodeMath[r]; ok {
			b.WriteString(rep)
		} else if r > 0x7e {
			b.WriteString(`\text{?}`)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// prose escapes text and turns the format's marks into LaTeX.
func prose(s string, figs FigureFiles) string {
	var b strings.Builder
	for len(s) > 0 {
		loc := imageRE.FindStringSubmatchIndex(s)
		if loc == nil {
			b.WriteString(marks(s))
			break
		}
		b.WriteString(marks(s[:loc[0]]))
		target := s[loc[4]:loc[5]]
		if file, ok := figs[target]; ok {
			b.WriteString("\\par\\begin{center}\\includegraphics[max width=\\linewidth,max height=7cm]{" + file + "}\\end{center}\n")
		} else {
			b.WriteString("[figure missing]")
		}
		s = s[loc[1]:]
	}
	return b.String()
}

// marks handles **bold**, *italic* and <u>underline</u> in escaped text.
func marks(s string) string {
	var b strings.Builder
	bold, italic, under := false, false, false
	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], "**"):
			if bold {
				b.WriteString("}")
			} else {
				b.WriteString("\\textbf{")
			}
			bold = !bold
			i += 2
		case s[i] == '*':
			if italic {
				b.WriteString("}")
			} else {
				b.WriteString("\\textit{")
			}
			italic = !italic
			i++
		case strings.HasPrefix(s[i:], "<u>") && !under:
			b.WriteString("\\underline{")
			under = true
			i += 3
		case strings.HasPrefix(s[i:], "</u>") && under:
			b.WriteString("}")
			under = false
			i += 4
		default:
			if m := blankRun.FindStringIndex(s[i:]); m != nil && m[0] == 0 {
				b.WriteString(`\rule[-0.3ex]{` + strconv.Itoa(min(8, 1+(m[1]-m[0])/3)) + `em}{0.4pt}`)
				i += m[1]
				continue
			}
			r, size := utf8.DecodeRuneInString(s[i:])
			b.WriteString(escape(r))
			i += size
		}
	}
	for _, open := range []bool{bold, italic, under} {
		if open {
			b.WriteString("}")
		}
	}
	return b.String()
}

func escape(r rune) string {
	switch r {
	case '\\':
		return `\textbackslash{}`
	case '{', '}', '$', '&', '#', '%', '_':
		return `\` + string(r)
	case '^':
		return `\^{}`
	case '~':
		return `\textasciitilde{}`
	case '<':
		return `\textless{}`
	case '>':
		return `\textgreater{}`
	case '|':
		return `\textbar{}`
	}
	if rep, ok := unicodeText[r]; ok {
		return rep
	}
	if r < 0x20 && r != '\t' {
		return ""
	}
	// Latin letters with accents, quotes and dashes: pdflatex's utf8 knows them.
	if r <= 0x17f || (r >= 0x2010 && r <= 0x2027) {
		return string(r)
	}
	return "?"
}

// esc is plain text (a title, a name) for LaTeX.
func esc(s string) string {
	var b strings.Builder
	for _, r := range s {
		b.WriteString(escape(r))
	}
	return b.String()
}

// Layout ------------------------------------------------------------------------

// Doc is what a booklet or key is made from.
type Doc struct {
	Code    string
	Title   string
	Subject string // english | math
	Modules []Module
	Qs      []Question
	Figs    map[int]FigureFiles // by question number (each question names its own figures)
	Stamp   string              // the content's hash, printed small and in the sheet's code
}

const preamble = `\documentclass[10pt]{article}
\usepackage[T1]{fontenc}
\usepackage[utf8]{inputenc}
\usepackage{mathptmx}
\usepackage[scaled=0.9]{helvet}
\usepackage{amsmath,amssymb}
\usepackage[a4paper,top=26mm,bottom=20mm,left=15mm,right=15mm,headheight=16mm,headsep=4mm,footskip=10mm]{geometry}
\usepackage{multicol}
\usepackage{graphicx}
\usepackage[export]{adjustbox}
\usepackage{fancyhdr}
\usepackage{lastpage}
\usepackage{xcolor}
\usepackage{enumitem}
\usepackage{array}
\usepackage{tikz}
\usepackage{eso-pic}
\usepackage{qrcode}
\usepackage{draftwatermark}
\SetWatermarkText{\sffamily\bfseries SAT MAKON}
\SetWatermarkScale{0.85}
\SetWatermarkColor[gray]{0.945}
\definecolor{mb}{HTML}{3E008E}
\setlength{\parindent}{0pt}
\setlength{\parskip}{3pt}
\setlength{\columnsep}{9mm}
\setlength{\columnseprule}{0.4pt}
\setlength{\emergencystretch}{3em}
\raggedbottom
\pagestyle{fancy}
\fancyhf{}
\renewcommand{\headrulewidth}{0.6pt}
\renewcommand{\headrule}{\hbox to\headwidth{\color{mb}\leaders\hrule height \headrulewidth\hfill}}
\fancyhead[L]{\raisebox{-1.5mm}{\includegraphics[height=12mm]{shield.pdf}}\hspace{2.5mm}\raisebox{2.4mm}{\sffamily\bfseries\large\color{mb}SAT MAKON}}
\fancyfoot[C]{\sffamily\small Page \thepage\ of \pageref{LastPage}}
\newcommand{\qnum}[1]{\par\noindent\colorbox{black}{\makebox[1.6em]{\color{white}\sffamily\bfseries #1}}\par\nobreak\vspace{2pt}}
\newcommand{\choice}[2]{\par\noindent\hangindent=1.7em\hangafter=1\makebox[1.7em][l]{#1)}#2}
\newcommand{\bubble}[1]{\tikz[baseline=-0.75ex]\node[circle,draw,line width=0.5pt,inner sep=0pt,minimum size=4.6mm,font=\fontsize{6.5}{7}\sffamily]{#1};}
\newcommand{\gridbox}{\tikz[baseline=-0.75ex]\draw[line width=0.5pt] (0,-2.2mm) rectangle (27mm,2.2mm);}
\newcommand{\cornermark}{\rule{6mm}{6mm}}
\fancypagestyle{sheet}{\fancyhf{}\renewcommand{\headrulewidth}{0pt}\fancyfoot[C]{\sffamily\small Page \thepage\ of \pageref{LastPage}}}
`

var subjectName = map[string]string{"english": "Reading and Writing", "math": "Math"}

// Booklet is the test as students get it: a cover, each module in two
// columns, and the answer sheet at the end.
func Booklet(d Doc) string {
	var b strings.Builder
	b.WriteString(preamble)
	fmt.Fprintf(&b, "\\fancyhead[R]{\\sffamily\\small %s\\\\\\footnotesize %s, test %s}\n", esc(d.Title), subjectName[d.Subject], esc(d.Code))
	b.WriteString("\\begin{document}\n")
	cover(&b, d)
	for mi, m := range d.Modules {
		qs := moduleQs(d.Qs, mi+1)
		if len(qs) == 0 {
			continue
		}
		b.WriteString("\\clearpage\n")
		moduleHead(&b, d, mi, m, len(qs))
		b.WriteString("\\begin{multicols}{2}\n")
		for _, q := range qs {
			question(&b, q, d.Figs[q.Number])
		}
		b.WriteString("\\end{multicols}\n")
		b.WriteString("\\vspace{6mm}\\begin{center}\\sffamily\\bfseries STOP\\\\[1mm]\\normalfont\\small If you finish before time is called, check your work on this module only.\\end{center}\n")
	}
	answerSheet(&b, d)
	b.WriteString("\\end{document}\n")
	return b.String()
}

func moduleQs(qs []Question, module int) []Question {
	var out []Question
	for _, q := range qs {
		if q.Module == module {
			out = append(out, q)
		}
	}
	return out
}

func moduleTitle(m Module, i int) string {
	if strings.TrimSpace(m.Title) != "" {
		return m.Title
	}
	return "Module " + strconv.Itoa(i+1)
}

func cover(b *strings.Builder, d Doc) {
	b.WriteString("\\thispagestyle{empty}\n\\begin{center}\n\\vspace*{18mm}\n\\includegraphics[height=46mm]{shield.pdf}\\\\[8mm]\n")
	fmt.Fprintf(b, "{\\sffamily\\bfseries\\Huge\\color{mb} %s}\\\\[4mm]\n", esc(d.Title))
	fmt.Fprintf(b, "{\\sffamily\\Large %s}\\\\[2mm]{\\sffamily\\small Test %s}\\\\[14mm]\n", subjectName[d.Subject], esc(d.Code))
	b.WriteString("\\begin{tabular}{>{\\sffamily}l>{\\sffamily}r>{\\sffamily}r}\n\\hline\n")
	for mi, m := range d.Modules {
		n := len(moduleQs(d.Qs, mi+1))
		if n == 0 {
			continue
		}
		minutes := ""
		if m.Minutes > 0 {
			minutes = strconv.Itoa(m.Minutes) + " minutes"
		}
		fmt.Fprintf(b, "%s & %d questions & %s \\\\\n", esc(moduleTitle(m, mi)), n, minutes)
	}
	b.WriteString("\\hline\n\\end{tabular}\\\\[16mm]\n")
	b.WriteString("\\begin{minipage}{0.78\\linewidth}\\sffamily\\small\n")
	b.WriteString("Write every answer on the answer sheet at the end of this booklet, in pen. Answers written only in the booklet are not counted. Each question has one answer. You may write in the booklet as you work.\n")
	b.WriteString("\\end{minipage}\n\\vfill\n")
	fmt.Fprintf(b, "{\\sffamily\\footnotesize\\color{gray} %s}\n", esc(d.Stamp))
	b.WriteString("\\end{center}\n")
}

func moduleHead(b *strings.Builder, d Doc, mi int, m Module, n int) {
	minutes := ""
	if m.Minutes > 0 {
		minutes = ", " + strconv.Itoa(m.Minutes) + " minutes"
	}
	fmt.Fprintf(b, "\\noindent\\colorbox{mb}{\\parbox{\\dimexpr\\linewidth-2\\fboxsep}{\\color{white}\\sffamily\\bfseries\\large %s\\hfill\\normalsize %d questions%s}}\\par\\vspace{2mm}\n",
		esc(moduleTitle(m, mi)), n, minutes)
	dir := strings.TrimSpace(m.Directions)
	if dir == "" && d.Subject == "math" {
		dir = "Solve each problem and choose the correct answer, or write your answer in its box on the answer sheet. " +
			"For a question with no choices, write one answer only: a whole number, a decimal or a fraction (such as 3.5 or 7/2), and a negative sign if it is negative."
	}
	if dir != "" {
		fmt.Fprintf(b, "{\\small\\textbf{Directions.} %s}\\par\\vspace{3mm}\n", latexOf(dir, nil))
	}
}

func question(b *strings.Builder, q Question, figs FigureFiles) {
	b.WriteString("\\begin{minipage}{\\linewidth}\n")
	fmt.Fprintf(b, "\\qnum{%d}\n", q.Number)
	if q.Passage != nil && strings.TrimSpace(*q.Passage) != "" {
		b.WriteString(latexOf(*q.Passage, figs) + "\n\\vspace{2pt}\n")
	}
	b.WriteString(latexOf(q.Stem, figs) + "\n")
	if q.Type == "mcq" {
		b.WriteString("\\vspace{2pt}\n")
		for _, l := range []string{"A", "B", "C", "D"} {
			if c, ok := q.Choices[l]; ok {
				fmt.Fprintf(b, "\\choice{%s}{%s}\n", l, strings.TrimSuffix(latexOf(c, figs), "\\par"))
			}
		}
	}
	b.WriteString("\\end{minipage}\\par\\vspace{7mm}\n")
}

// answerSheet: the student's name, group and date, the test's code and a QR
// code, a box per module (bubbles for choices, a box for written answers),
// numbered as the examiners type them, with a mark in each corner.
func answerSheet(b *strings.Builder, d Doc) {
	b.WriteString("\\clearpage\n\\pagestyle{sheet}\n\\AddToShipoutPictureFG{%\n" +
		"\\AtPageLowerLeft{\\put(\\LenToUnit{8mm},\\LenToUnit{8mm}){\\cornermark}}%\n" +
		"\\AtPageLowerLeft{\\put(\\LenToUnit{\\dimexpr\\paperwidth-14mm\\relax},\\LenToUnit{8mm}){\\cornermark}}%\n" +
		"\\AtPageUpperLeft{\\put(\\LenToUnit{8mm},\\LenToUnit{-14mm}){\\cornermark}}%\n" +
		"\\AtPageUpperLeft{\\put(\\LenToUnit{\\dimexpr\\paperwidth-14mm\\relax},\\LenToUnit{-14mm}){\\cornermark}}}\n")
	b.WriteString("\\begin{minipage}[t]{0.74\\linewidth}\\vspace{0pt}\n")
	b.WriteString("\\raisebox{-2.5mm}{\\includegraphics[height=11mm]{shield.pdf}}\\hspace{3mm}{\\sffamily\\bfseries\\LARGE\\color{mb} Answer sheet}\\\\[2mm]\n")
	fmt.Fprintf(b, "{\\sffamily %s, %s, test %s}\\\\[5mm]\n", esc(d.Title), subjectName[d.Subject], esc(d.Code))
	b.WriteString("{\\sffamily Name\\ \\rule{0.7\\linewidth}{0.4pt}}\\\\[5mm]\n")
	b.WriteString("{\\sffamily Group\\ \\rule{0.36\\linewidth}{0.4pt}\\hspace{4mm}Date\\ \\rule{0.24\\linewidth}{0.4pt}}\n")
	b.WriteString("\\end{minipage}\\hfill\n\\begin{minipage}[t]{0.22\\linewidth}\\vspace{0pt}\\raggedleft\n")
	fmt.Fprintf(b, "\\qrcode[height=24mm]{SATMAKON|%s|%s}\\\\[1mm]{\\sffamily\\scriptsize %s %s}\n", qrSafe(d.Code), qrSafe(d.Stamp), esc(d.Code), esc(d.Stamp))
	b.WriteString("\\end{minipage}\\par\\vspace{4mm}\n")
	b.WriteString("{\\sffamily\\small Fill one bubble for each question, completely, in pen. For a question with no choices, write your answer in its box. Make no other marks on this sheet.}\\par\\vspace{3mm}\n")
	for mi, m := range d.Modules {
		qs := moduleQs(d.Qs, mi+1)
		if len(qs) == 0 {
			continue
		}
		fmt.Fprintf(b, "\\noindent{\\sffamily\\bfseries %s}\\par\\vspace{1mm}\n", esc(moduleTitle(m, mi)))
		b.WriteString("\\noindent\\fbox{\\parbox{\\dimexpr\\linewidth-2\\fboxsep-2\\fboxrule}{\\vspace{1mm}\\setlength{\\columnseprule}{0pt}\\begin{multicols}{3}\n")
		for _, q := range qs {
			fmt.Fprintf(b, "\\noindent\\makebox[7mm][r]{\\sffamily\\bfseries\\small %d}\\hspace{2mm}", q.Number)
			if q.Type == "mcq" {
				b.WriteString("\\bubble{A}\\,\\bubble{B}\\,\\bubble{C}\\,\\bubble{D}")
			} else {
				b.WriteString("\\gridbox")
			}
			b.WriteString("\\par\\vspace{1.6mm}\n")
		}
		b.WriteString("\\end{multicols}\\vspace{-2mm}}}\\par\\vspace{4mm}\n")
	}
}

var qrUnsafe = regexp.MustCompile(`[^A-Za-z0-9 ._-]`)

func qrSafe(s string) string { return qrUnsafe.ReplaceAllString(s, "") }

// Key is the examiners' copy: each module's answers in a table, then every
// question's solution.
func Key(d Doc) string {
	var b strings.Builder
	b.WriteString(preamble)
	fmt.Fprintf(&b, "\\fancyhead[R]{\\sffamily\\small Answer key, examiners only\\\\\\footnotesize %s, test %s}\n", esc(d.Title), esc(d.Code))
	b.WriteString("\\begin{document}\n")
	fmt.Fprintf(&b, "{\\sffamily\\bfseries\\LARGE\\color{mb} Answer key}\\\\[1mm]{\\sffamily %s, %s, test %s}\\par\\vspace{5mm}\n",
		esc(d.Title), subjectName[d.Subject], esc(d.Code))
	for mi, m := range d.Modules {
		qs := moduleQs(d.Qs, mi+1)
		if len(qs) == 0 {
			continue
		}
		fmt.Fprintf(&b, "{\\sffamily\\bfseries %s}\\par\\vspace{1mm}\n", esc(moduleTitle(m, mi)))
		b.WriteString("{\\setlength{\\columnseprule}{0pt}\\begin{multicols}{4}\\sffamily\\small\n")
		for _, q := range qs {
			fmt.Fprintf(&b, "\\makebox[8mm][r]{\\bfseries %d}\\hspace{3mm}%s\\par\n", q.Number, esc(answerText(q)))
		}
		b.WriteString("\\end{multicols}}\\vspace{3mm}\n")
	}
	b.WriteString("\\clearpage\n{\\sffamily\\bfseries\\Large\\color{mb} Solutions}\\par\\vspace{3mm}\n\\begin{multicols}{2}\n")
	for _, q := range d.Qs {
		b.WriteString("\\begin{minipage}{\\linewidth}\n")
		fmt.Fprintf(&b, "\\qnum{%d}{\\sffamily\\bfseries Answer: %s}", q.Number, esc(answerText(q)))
		if q.Skill != "" {
			diff := ""
			if q.Difficulty != nil {
				diff = ", " + *q.Difficulty
			}
			fmt.Fprintf(&b, "\\\\{\\sffamily\\footnotesize\\color{gray} %s%s}", esc(q.Skill), esc(diff))
		}
		b.WriteString("\\par\\vspace{1mm}\n")
		if strings.TrimSpace(q.Explanation) != "" {
			b.WriteString("{\\small " + latexOf(q.Explanation, d.Figs[q.Number]) + "}\n")
		}
		b.WriteString("\\end{minipage}\\par\\vspace{5mm}\n")
	}
	b.WriteString("\\end{multicols}\n\\end{document}\n")
	return b.String()
}

// answerText is the key's answer: the letter, or the accepted forms.
func answerText(q Question) string {
	if q.Type == "mcq" {
		if q.Correct != nil {
			return *q.Correct
		}
		return "?"
	}
	if len(q.Accepted) == 0 {
		return "?"
	}
	return strings.Join(q.Accepted, " or ")
}

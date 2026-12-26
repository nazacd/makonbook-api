package ownhomework

import (
	"math/big"
	"slices"
	"strings"

	"github.com/nazacd/makonbook-api/internal/practice"
)

// Counts tells a teacher how a typed answer will be marked: some ways of
// writing it that are right, and what else counts. So one who typed 2,125 for
// two and an eighth sees that it is read as 2125.
type Counts struct {
	Examples []string `json:"examples"`
	Note     string   `json:"note"`
}

const maxExamples = 6

func countsOf(stem string, accepted []string) *Counts { return askedBy(stem).counts(accepted) }

func (q prompt) counts(accepted []string) *Counts {
	if len(accepted) == 0 {
		return nil
	}
	out := &Counts{}
	add := func(all ...string) {
		for _, a := range all {
			if len(out.Examples) < maxExamples && !slices.Contains(out.Examples, a) {
				out.Examples = append(out.Examples, a)
			}
		}
	}
	add(accepted...)
	first := accepted[0]
	switch q.kindOf(accepted) {
	case practice.AnswerNumber:
		core, unit := q.split(first)
		if n, ok := number(core); ok {
			if unit != "" {
				add(core)
			}
			add(written(n)...)
		}
		out.Note = "The number counts in any form: a fraction or a decimal, with a point or a comma, thousands with a comma, a space or neither."
		if unit == "" {
			if unit = q.unitAsked(); unit != "" {
				add(withUnit(core, unit))
			}
		}
		if unit != "" {
			out.Note += " It counts with or without its unit."
		}
		out.Note += " A calculation left as it is, such as 3 + 2, doesn't count."
	case kindList:
		parts := items(plain(first), 0)
		whole := !slices.ContainsFunc(parts, func(p string) bool { return strings.ContainsAny(p, "., ") })
		add(strings.Join(parts, "; "), strings.Join(parts, ", "))
		if whole {
			add(strings.Join(parts, ","))
		}
		switch q.orderOf(plain(first)) {
		case orderNamed:
			out.Examples = out.Examples[:min(len(accepted), maxExamples)]
			values := make([]string, len(parts))
			for i, p := range parts {
				values[i] = plain(p)
			}
			slices.Reverse(parts)
			add(strings.Join(parts, "; "), strings.Join(values, "; "))
			out.Note = "Each value counts by its name, in any order. Without the names, in this order."
		case orderGiven:
			out.Note = "The values count in this order only, with ; or a comma between them."
		default:
			slices.Reverse(parts)
			add(strings.Join(parts, "; "))
			out.Note = "The values count in any order, with ; or a comma between them."
		}
	case kindEquation:
		out.Note = "Any equal equation counts, such as the same line written another way."
	case kindExpression:
		out.Note = "Any equal expression counts, however it is written."
		switch form, _ := q.task(); form {
		case "expand":
			out.Note = "Any equal expression counts, with the brackets opened and like terms collected."
		case "factor":
			out.Note = "Any equal product counts, in any order."
		case "reduce", "simplify", "value":
			out.Note = "Any equal expression counts, once it is worked out as far as this one."
		}
	default:
		if p := pair.FindStringSubmatch(plain(first)); p != nil {
			a, b := strings.TrimSpace(p[1]), strings.TrimSpace(p[2])
			add("("+a+", "+b+")", "("+a+"; "+b+")")
			out.Note = "The two values count in this order, in brackets."
			break
		}
		add(strings.ToLower(first))
		out.Note = "Capitals, a full stop at the end, the kind of apostrophe and an article (a, the) don't matter. Other words don't count: add them to the accepted answers."
		if aboutArticles.MatchString(q.whole) {
			out.Note = "The article counts here. Capitals, a full stop at the end and the kind of apostrophe don't matter. Other words don't count: add them to the accepted answers."
		}
	}
	return out
}

// unitAsked is a unit the question asks an answer in.
func (q prompt) unitAsked() string {
	for _, m := range wantsUnit.FindAllStringSubmatch(q.words, -1) {
		if n, known := unitOf(m[1]); known && q.takes(n) {
			return n
		}
	}
	return ""
}

func withUnit(core, unit string) string {
	switch unit {
	case "$", "€", "£":
		return unit + core
	case "%", "°":
		return core + unit
	}
	return core + " " + unit
}

// written are a number's usual forms.
func written(n *big.Rat) []string {
	if n.IsInt() {
		s := n.RatString()
		digits := strings.TrimPrefix(s, "-")
		if len(digits) < 4 {
			return []string{s}
		}
		group := func(by string) string {
			out := ""
			for i, d := range digits {
				if i > 0 && (len(digits)-i)%3 == 0 {
					out += by
				}
				out += string(d)
			}
			return strings.TrimSuffix(s, digits) + out
		}
		return []string{s, group(","), group(" ")}
	}
	var out []string
	if places, exact := n.FloatPrec(); exact && places <= 4 {
		d := n.FloatString(places)
		out = append(out, d, strings.Replace(d, ".", ",", 1))
	}
	if n.Denom().Cmp(big.NewInt(100)) <= 0 {
		out = append(out, n.RatString())
	}
	return out
}

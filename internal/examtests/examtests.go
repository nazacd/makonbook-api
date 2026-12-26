// Package examtests is the examiners' test library (spec 40.5): the tests
// exam sittings are sat on, each with its questions, its booklet and key as
// PDFs in MakonBook's private bucket, and where it came from: an imported
// PDF that Claude read, solved and laid out, or an old exam variant. Only
// the exams right (examiners, the CEO, the IT moderator) reads any of it.
package examtests

import (
	"time"
)

// States of a test. A ready test a sitting uses is "used" (derived).
const (
	StateImporting = "importing" // Claude is reading it
	StateFailed    = "failed"    // the import stopped; it can be tried again
	StateReview    = "review"    // an examiner has to look at it and approve it
	StateReady     = "ready"     // approved: sittings can use it
)

// Flags on a question, for the examiner's review.
const (
	FlagSolversDisagree = "solvers_disagree" // the two solutions gave different answers
	FlagKeyDiffers      = "key_differs"      // the original's key gives another answer
	FlagNotSolved       = "not_solved"       // a solution failed or was declined
	FlagFigureCut       = "figure_cut"       // a figure couldn't be redrawn: the cut from the original is used
	FlagUnclear         = "unclear"          // the reader couldn't read part of it
)

// Module is a part of a test sat in one go.
type Module struct {
	Title      string `json:"title"`
	Minutes    int    `json:"minutes"`
	Directions string `json:"directions"`
}

// Figure is a picture in a question. Name is how the text refers to it:
// ![alt](fig:<name>), or ![alt](r2:<key>) for the bank's figures of an old
// variant (Bank, Name = Key, in SAT MAKON's bucket). Key is the file shown.
type Figure struct {
	Name    string `json:"name"`
	Alt     string `json:"alt"`
	Key     string `json:"key"`
	Kind    string `json:"kind"` // svg | png | jpg | gif | webp
	Bank    bool   `json:"bank,omitempty"`
	Cut     string `json:"cut,omitempty"`     // the crop from the original page (PNG)
	Redrawn string `json:"redrawn,omitempty"` // Claude's SVG
	Match   *bool  `json:"match,omitempty"`   // whether the redraw matches the crop
	Note    string `json:"note,omitempty"`    // what the comparison found
	Page    int    `json:"page,omitempty"`    // where it is in the original
}

// Solve is one of the two solutions of an imported question.
type Solve struct {
	Answer     string `json:"answer"`
	Solution   string `json:"solution"`
	Domain     string `json:"domain,omitempty"`
	Skill      string `json:"skill,omitempty"`
	Difficulty string `json:"difficulty,omitempty"`
	Ordered    string `json:"ordered,omitempty"` // a homework's: whether the order of several values counts
	Model      string `json:"model"`
	Error      string `json:"error,omitempty"`
}

// Question is one question of a test, numbered as the examiners type it.
type Question struct {
	Number      int               `json:"number"`
	Module      int               `json:"module"`
	Type        string            `json:"type"` // mcq | grid_in
	Passage     *string           `json:"passage"`
	Stem        string            `json:"stem"`
	Choices     map[string]string `json:"choices"`
	Figures     []Figure          `json:"figures"`
	Correct     *string           `json:"correct"`
	Accepted    []string          `json:"accepted"`
	Explanation string            `json:"explanation"`
	Domain      string            `json:"domain"`
	Skill       string            `json:"skill"`
	Difficulty  *string           `json:"difficulty"`
	SourceKey   *string           `json:"source_key"` // what the original's key says
	Solves      []Solve           `json:"solves"`
	Flags       []string          `json:"flags"`
	CheckedBy   *string           `json:"checked_by"`
	CheckedAt   *time.Time        `json:"checked_at"`
	Page        *int              `json:"page"`
	// Cut is the question's picture out of its page (Options.QuestionCuts;
	// never for the exam library).
	Cut string `json:"-"`
	// Label is the number printed on a homework's question, with its letter.
	Label string `json:"-"`
}

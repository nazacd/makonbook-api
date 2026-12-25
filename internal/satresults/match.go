package satresults

import (
	"time"

	"github.com/nazacd/makonbook-api/internal/hollihop"
)

// How a report's name was settled.
type Outcome string

const (
	// Matched: one HolliHop student, sure enough to count without a person.
	Matched Outcome = "matched"
	// Unclear: someone has to choose among the candidates.
	Unclear Outcome = "unclear"
	// Later: the student only joined after the test, so it isn't ours.
	Later Outcome = "later"
	// Unknown: nobody in HolliHop has a name like it.
	Unknown Outcome = "unknown"
)

// The thresholds the matching keeps.
const (
	// sure is the likeness a name needs to be matched without a person, with
	// every word at least sureWord alike.
	sure, sureWord = 0.9, 0.8
	// maybe is the likeness below which a candidate isn't worth offering.
	maybe = 0.8
	// rivalGap: another student this close to the best is a rival.
	rivalGap = 0.05
	// floor is the lowest likeness Find returns for review.
	floor = 0.7
)

// Candidate is a HolliHop student who may be the one on a report, with
// their enrollments.
type Candidate struct {
	Found
	Enrollments []hollihop.EdUnitStudent
}

// Decision is what matching made of a report's name.
type Decision struct {
	Outcome Outcome
	// Student is the one matched (Matched only).
	Student *Candidate
	// Why says, in words, how it was settled.
	Why string
	// Credits is the matched student's teacher per subject.
	Credits map[Subject]Credit
	// Partly: Unclear because no student who studied here before the test
	// is alike enough to be sure, not because several are.
	Partly bool
}

// Decide matches a name to one of the candidates (most alike first, as
// Find returns them) for a test on test day. sender is the HolliHop teacher
// known to post from the account the report came from, or 0: among rivals,
// the one they teach is the one. verdicts is what Claude said about the
// candidates under sureName (spec 37.3): when it was asked, its yes
// matches and its no waits for a person; nil matches as before.
func (g *Groups) Decide(cands []Candidate, test time.Time, sender int32, verdicts map[int32]NameVerdict) Decision {
	var eligible []Candidate
	for _, c := range cands {
		if Studied(c.Enrollments, test) {
			eligible = append(eligible, c)
		}
	}
	if len(eligible) == 0 {
		if len(cands) > 0 && cands[0].Score >= sure {
			return Decision{Outcome: Later, Why: "joined after the test"}
		}
		return Decision{Outcome: Unknown, Why: "no student with this name"}
	}
	top := eligible[0]
	var rivals []Candidate
	if asked(eligible, verdicts) && top.Score < sureName {
		// Someone much more alike who joined later is more likely the one.
		if best := cands[0]; best.Score >= sure && best.Score > top.Score+rivalGap {
			return Decision{Outcome: Later, Why: "the closest name joined after the test"}
		}
		var no []string
		for _, c := range eligible {
			v, ok := verdicts[c.ID]
			switch {
			case !ok:
			case v.Same:
				rivals = append(rivals, c)
			case v.Reason != "":
				no = append(no, v.Reason)
			}
		}
		switch len(rivals) {
		case 0:
			why := "Claude: not the same person"
			if len(no) > 0 {
				why += " (" + no[0] + ")"
			}
			for _, v := range verdicts {
				if v.Withheld {
					why = v.Reason
				}
			}
			return Decision{Outcome: Unclear, Why: why}
		case 1:
			c := rivals[0]
			why := "Claude: the same person"
			if r := verdicts[c.ID].Reason; r != "" {
				why += " (" + r + ")"
			}
			return Decision{Outcome: Matched, Student: &c, Why: why, Credits: g.Attribute(c.Enrollments, test)}
		}
		top = rivals[0]
	} else if top.Score < sure || top.Weakest < sureWord {
		// Someone much more alike who joined later is more likely the one
		// (when the one before is alike too, it's the same student's older
		// record more often than not).
		if best := cands[0]; best.Score >= sure && best.Score > top.Score+rivalGap {
			return Decision{Outcome: Later, Why: "the closest name joined after the test"}
		}
		if top.Score < maybe {
			return Decision{Outcome: Unknown, Why: "no name alike enough"}
		}
		return Decision{Outcome: Unclear, Why: "the name is only partly alike", Partly: true}
	}
	if rivals == nil {
		rivals = []Candidate{top}
		for _, c := range eligible[1:] {
			if c.Score >= top.Score-rivalGap {
				rivals = append(rivals, c)
			}
		}
	}
	credits := g.Attribute(top.Enrollments, test)
	if len(rivals) == 1 {
		return Decision{Outcome: Matched, Student: &top, Why: "name matched", Credits: credits}
	}
	same := true
	for _, r := range rivals[1:] {
		if !sameTeachers(credits, g.Attribute(r.Enrollments, test)) {
			same = false
			break
		}
	}
	if same {
		return Decision{Outcome: Matched, Student: &top, Why: "several records, the same teachers", Credits: credits}
	}
	if sender != 0 {
		var theirs []Candidate
		var theirCredits map[Subject]Credit
		for _, r := range rivals {
			cr := g.Attribute(r.Enrollments, test)
			for _, c := range cr {
				if c.TeacherID == sender {
					theirs = append(theirs, r)
					theirCredits = cr
					break
				}
			}
		}
		if len(theirs) == 1 {
			return Decision{Outcome: Matched, Student: &theirs[0], Why: "the sender's student among several", Credits: theirCredits}
		}
	}
	var studying []Candidate
	for _, r := range rivals {
		if active(r.Enrollments, test) {
			studying = append(studying, r)
		}
	}
	if len(studying) == 1 {
		s := studying[0]
		return Decision{Outcome: Matched, Student: &s, Why: "the one studying at the time", Credits: g.Attribute(s.Enrollments, test)}
	}
	return Decision{Outcome: Unclear, Why: "several students with this name"}
}

// asked reports whether Claude said anything about any of the candidates.
func asked(cands []Candidate, verdicts map[int32]NameVerdict) bool {
	for _, c := range cands {
		if _, ok := verdicts[c.ID]; ok {
			return true
		}
	}
	return false
}

// active: in a group in the two months before the test.
func active(enrollments []hollihop.EdUnitStudent, test time.Time) bool {
	for _, e := range enrollments {
		begin, end := day(e.BeginDate), day(e.EndDate)
		if !begin.IsZero() && !begin.After(test) && (end.IsZero() || !end.Before(test.Add(-window))) {
			return true
		}
	}
	return false
}

// sameTeachers: both have the same teacher in every subject either has.
func sameTeachers(a, b map[Subject]Credit) bool {
	for _, s := range Subjects {
		ca, oka := a[s]
		cb, okb := b[s]
		if oka != okb || ca.TeacherID != cb.TeacherID {
			return false
		}
	}
	return true
}

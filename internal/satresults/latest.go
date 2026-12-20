package satresults

import (
	"context"
	"time"

	"github.com/nazacd/makonbook-api/internal/places"
	db "github.com/nazacd/makonbook-api/internal/satresults/satresultsdb"
)

// The latest score (spec 37.7, D69): when a student HolliHop knows has more
// than one score in a subject, the points are the latest sitting's, and the
// sittings before it earn none, as long as the student was still in the
// subject's groups, or had left them two months or less before that latest
// test. A later sitting taken after that earns nothing itself and cancels
// nothing. The sittings before keep counting in the statistics, and their
// bonuses stay paid (spec 37.11): only their points go. A student's
// sittings are kept in order so their score's changes can be followed
// (the certificate's score history).

type sitKey struct {
	student int32
	subj    Subject
}

// attempt is a counted result's sitting.
type attempt struct {
	id   int64
	test time.Time
}

// after says whether a sitting comes after another: a later test, or the
// same day sent later.
func (s attempt) after(o attempt) bool {
	if !s.test.Equal(o.test) {
		return s.test.After(o.test)
	}
	return s.id > o.id
}

// latestScores is the sitting that carries each student's points in each
// subject.
type latestScores map[sitKey]attempt

// latestOf finds them: per student and subject, the latest sitting with a
// score, taken while the student was still ours (stillOurs). Offices left
// out of the statistics (spec 38.5) don't count.
func latestOf(rows []db.SittingsRow, pl *places.Places) latestScores {
	out := latestScores{}
	for _, r := range rows {
		subj := Subject(r.Subject)
		if score(subj, r.ReadingWriting, r.Math) <= 0 || (r.OfficeID.Valid && pl.Excluded(r.OfficeID.Int32)) ||
			!stillOurs(r.TestDate.Time, r.StudiedUntil.Time) {
			continue
		}
		k, s := sitKey{r.StudentID, subj}, attempt{r.ID, r.TestDate.Time}
		if cur, ok := out[k]; !ok || s.after(cur) {
			out[k] = s
		}
	}
	return out
}

// replacedBy is the later sitting that has the student's points in the
// subject instead of this one, if there is one.
func (l latestScores) replacedBy(student int32, subj Subject, id int64, test time.Time) (attempt, bool) {
	cur, ok := l[sitKey{student, subj}]
	if !ok || !cur.after(attempt{id, test}) {
		return attempt{}, false
	}
	return cur, true
}

// latest reads the sittings of one student (0: every student) and finds
// the ones with the points.
func (s *Service) latest(ctx context.Context, q *db.Queries, pl *places.Places, student int32) (latestScores, error) {
	rows, err := q.Sittings(ctx, student)
	if err != nil {
		return nil, err
	}
	return latestOf(rows, pl), nil
}

// replacedWords is why a sitting earns no points: a later score has them.
func replacedWords(s attempt) string {
	return "the score of " + longDate(s.test) + " has the points"
}

// longDate is a date as people write it: 14 March 2026.
func longDate(d time.Time) string {
	return d.Format("2 January 2006")
}

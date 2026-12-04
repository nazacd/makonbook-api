package arena

import (
	"context"
	"encoding/hex"
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/arena/arenadb"
)

// order of difficulties in a game, and where to look when one runs short.
var (
	difficulties = []string{"easy", "medium", "hard"}
	neighbours   = map[string][]string{"easy": {"medium"}, "medium": {"easy", "hard"}, "hard": {"medium"}}
)

// draw picks n questions for a game: approved multiple-choice questions of
// the subject and topics (none: all), mix per difficulty, preferring
// questions none of the players met in the Arena lately and never one in
// used (earlier games of the match). Short of a difficulty, a neighbouring
// one, then any; short of questions, fewer (never none). Easy to hard.
func (e *Engine) draw(ctx context.Context, subject string, topics []string, n int, mix map[string]int, players []int64, used map[string]bool) ([]string, error) {
	skills := make([]string, 0, len(topics))
	for _, t := range topics {
		skills = append(skills, strings.ToLower(strings.TrimSpace(t)))
	}
	q := arenadb.New(e.pool)
	cands, err := q.Candidates(ctx, arenadb.CandidatesParams{Subject: subject, Skills: skills})
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	if len(players) > 0 {
		rows, err := q.SeenQuestions(ctx, arenadb.SeenQuestionsParams{Players: players, Since: ts(e.now().Add(-seenFor))})
		if err != nil {
			return nil, err
		}
		for _, id := range rows {
			seen[uuidString(id)] = true
		}
	}
	// Two pools per difficulty: unseen, then seen.
	pools := map[bool]map[string][]string{false: {}, true: {}}
	for _, c := range cands {
		id := uuidString(c.ID)
		if used[id] {
			continue
		}
		pools[seen[id]][c.Difficulty] = append(pools[seen[id]][c.Difficulty], id)
	}
	for _, byDiff := range pools {
		for d := range byDiff {
			rand.Shuffle(len(byDiff[d]), func(i, j int) { byDiff[d][i], byDiff[d][j] = byDiff[d][j], byDiff[d][i] }) //nolint:gosec // which questions come
		}
	}
	taken := map[string]bool{}
	byDiff := map[string][]string{}
	take := func(d string, from string, seenPool bool) bool {
		for _, id := range pools[seenPool][from] {
			if !taken[id] {
				taken[id] = true
				byDiff[d] = append(byDiff[d], id)
				return true
			}
		}
		return false
	}
	any := append(slices.Clone(difficulties), "")
	for _, d := range difficulties {
		for range mix[d] {
			ok := false
			for _, seenPool := range []bool{false, true} {
				for _, from := range append(append([]string{d}, neighbours[d]...), any...) {
					if take(d, from, seenPool) {
						ok = true
						break
					}
				}
				if ok {
					break
				}
			}
			if !ok {
				break
			}
		}
	}
	var out []string
	for _, d := range difficulties {
		out = append(out, byDiff[d]...)
	}
	if len(out) == 0 {
		return nil, ErrNoQuestions
	}
	if len(out) > n {
		out = out[:n]
	}
	return out, nil
}

func uuidString(u pgtype.UUID) string {
	if !u.Valid {
		return ""
	}
	b := u.Bytes
	return hex.EncodeToString(b[0:4]) + "-" + hex.EncodeToString(b[4:6]) + "-" + hex.EncodeToString(b[6:8]) + "-" +
		hex.EncodeToString(b[8:10]) + "-" + hex.EncodeToString(b[10:16])
}

func parseUUID(s string) (pgtype.UUID, bool) {
	var u pgtype.UUID
	if err := u.Scan(s); err != nil || !u.Valid {
		return pgtype.UUID{}, false
	}
	return u, true
}

func uuids(ids []string) []pgtype.UUID {
	out := make([]pgtype.UUID, 0, len(ids))
	for _, id := range ids {
		if u, ok := parseUUID(id); ok {
			out = append(out, u)
		}
	}
	return out
}

func textOf(s *string) pgtype.Text {
	if s == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: *s, Valid: true}
}

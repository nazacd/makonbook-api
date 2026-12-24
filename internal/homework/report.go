package homework

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/homework/homeworkdb"
)

// reportReasons: a message to the admins' chat names this many reasons.
const reportReasons = 5

// reLong is a number a reason may repeat (a phone, a chat, a message id).
var reLong = regexp.MustCompile(`\+?\d{6,}`)

// Report tells the admins' chat of the alerts that ended failed or unknown
// since it was last told, at most every ReportEvery: how many of each kind,
// channel and status, and why, with no name and no number. When the chat
// can't be told they wait for the next pass.
func (s *Service) Report(ctx context.Context) error {
	if s.notifier == nil {
		return nil
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := homeworkdb.New(tx)
		now := s.now()
		if _, err := q.LockReport(ctx, ts(now.Add(-ReportEvery))); errors.Is(err, pgx.ErrNoRows) {
			return nil // told lately, or being told
		} else if err != nil {
			return err
		}
		rows, err := q.AlertsToReport(ctx)
		if err != nil || len(rows) == 0 {
			return err
		}
		ids := make([]int64, len(rows))
		for i, r := range rows {
			ids[i] = r.ID
		}
		if err := s.notifier.Notify(ctx, reportText(rows, s.adminURL)); err != nil {
			return err
		}
		if err := q.AlertsReported(ctx, ids); err != nil {
			return err
		}
		return q.SetReported(ctx, ts(now))
	})
}

func reportText(rows []homeworkdb.AlertsToReportRow, adminURL string) string {
	counts, reasons := map[string]int{}, map[string]int{}
	for _, r := range rows {
		channel := map[string]string{ChannelSMS: "SMS", ChannelTelegram: "Telegram"}[r.Channel]
		status := "not sent"
		if r.Status == AlertUnknown {
			status = "unclear, not sent again"
		}
		counts[fmt.Sprintf("%s by %s, %s", r.Kind, channel, status)]++
		reasons[clip(reLong.ReplaceAllString(r.Error, "…"), 200)]++
	}
	most := func(m map[string]int) []string {
		keys := slices.Collect(maps.Keys(m))
		slices.SortFunc(keys, func(a, b string) int { return cmp.Or(m[b]-m[a], strings.Compare(a, b)) })
		return keys
	}
	var b strings.Builder
	fmt.Fprintf(&b, "MakonBook: %d parent alerts failed.\n", len(rows))
	for _, k := range most(counts) {
		fmt.Fprintf(&b, "%d %s\n", counts[k], k)
	}
	b.WriteString("Why:")
	for i, k := range most(reasons) {
		if i == reportReasons {
			fmt.Fprintf(&b, "\nand %d more reasons", len(reasons)-reportReasons)
			break
		}
		fmt.Fprintf(&b, "\n%d: %s", reasons[k], k)
	}
	if adminURL != "" {
		b.WriteString("\n" + adminURL + "/support/alerts")
	}
	return b.String()
}

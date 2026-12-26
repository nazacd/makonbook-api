package ownhomework

import (
	"context"
	"math"
	"time"

	"github.com/nazacd/makonbook-api/internal/ownhomework/ownhomeworkdb"
)

// The month's money (spec 46.10): reading PDFs may cost so many dollars a
// month, everyone's together. An upload is let in only while about what it
// will cost is still there, besides what the ones let in before it still
// need; the worker looks again before each request (hold), so a file that
// turns out dearer stops instead of passing the ceiling.

const (
	micro = 1_000_000 // millionths in a dollar

	// About what a PDF costs, from the estimate of 46.3 (46 cents for 4
	// pages with 20 questions): what it is let in by.
	importPage  = 120_000
	importLeast = 300_000

	problemMonth = "month_limit"
)

func aboutImport(pages int) int64 { return max(importLeast, int64(pages)*importPage) }

// pdfMost is the most one PDF may cost, all its tries together: one and a
// half times what it is let in by, and what solving its questions twice takes.
// Nothing is asked for past it (allowed.keep).
func pdfMost(pages, questions int) int64 {
	return aboutImport(pages)*3/2 + int64(min(questions, maxQuestions))*2*aboutSolve
}

func dollarsMicro(d int32) int64 { return int64(d) * micro }

// dollars rounds to a cent, as the panel shows it.
func dollars(m int64) float64 { return math.Round(float64(m)/micro*100) / 100 }

// month is the first day of the month it is now, in the school's zone.
func (s *Service) month() time.Time {
	y, m, _ := s.now().In(s.loc).Date()
	return time.Date(y, m, 1, 0, 0, 0, 0, time.UTC)
}

// moneyLeft is what an upload could still use this month.
// upto: as one import sees it, with only those let in before it (0: all).
func (s *Service) moneyLeft(ctx context.Context, q *ownhomeworkdb.Queries, set ownhomeworkdb.HomeworkSetting, upto int64) (int64, error) {
	spent, err := q.SpentInMonth(ctx, date(s.month()))
	if err != nil {
		return 0, err
	}
	waiting, err := q.WaitingCost(ctx, ownhomeworkdb.WaitingCostParams{Least: importLeast, Page: importPage, Upto: upto})
	return dollarsMicro(set.MonthDollars) - spent - waiting, err
}

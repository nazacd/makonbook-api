package tutor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/nazacd/makonbook-api/internal/tutor/tutordb"
)

// Making every guide ahead of time (makonbook tutor prepare): the questions
// without one go to Claude's Message Batches API, at half the price, and the
// guides are kept as they come back. Questions with a figure are left to be
// made when first needed (a figure's link wouldn't last a batch's wait).

// Batcher makes many guides in one batch.
type Batcher interface {
	GuidesBatch(ctx context.Context, qs []Question, progress func(string)) (map[string]Guide, map[string]string, error)
}

// PrepareAll makes the guides of up to limit approved questions that have
// none, in one batch, and keeps them. It reports what it does to progress.
func (s *Service) PrepareAll(ctx context.Context, limit int, progress func(string)) (int, error) {
	b, ok := s.brain.(Batcher)
	if !ok {
		return 0, ErrUnavailable
	}
	if limit <= 0 {
		limit = 1000
	}
	db := tutordb.New(s.pool)
	ids, err := db.MissingGuides(ctx, int32(min(limit, 100000))) //nolint:gosec // capped
	if err != nil {
		return 0, err
	}
	var qs []Question
	for _, id := range ids {
		pq, err := s.bank.BankQuestions(ctx, []string{uuidString(id)})
		if err != nil {
			return 0, err
		}
		q, ok := pq[uuidString(id)]
		if !ok || len(q.Figures) > 0 {
			continue
		}
		qs = append(qs, Question{PackageQuestion: q, Subject: subjectOf(q)})
	}
	if len(qs) == 0 {
		progress("every question without a figure has its guide")
		return 0, nil
	}
	progress(fmt.Sprintf("%d questions go in a batch", len(qs)))
	guides, models, err := b.GuidesBatch(ctx, qs, progress)
	if err != nil {
		return 0, err
	}
	made := 0
	for _, q := range qs {
		g, ok := guides[q.ID]
		if !ok {
			continue
		}
		raw, err := json.Marshal(tidyGuide(g, q))
		if err != nil {
			return made, err
		}
		if err := db.PutGuide(ctx, tutordb.PutGuideParams{QuestionID: mustUUID(q.ID), Version: q.Version, Guide: raw, Model: models[q.ID]}); err != nil {
			return made, err
		}
		made++
	}
	return made, nil
}

// GuidesBatch sends the guides as one batch and waits for it (most end
// within the hour; a day at most).
func (c *Claude) GuidesBatch(ctx context.Context, qs []Question, progress func(string)) (map[string]Guide, map[string]string, error) {
	reqs := make([]anthropic.BetaMessageBatchNewParamsRequest, 0, len(qs))
	models := map[string]string{}
	for _, q := range qs {
		model := c.modelFor(q)
		models[q.ID] = model
		msgs := []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(contextBlocks(q, true, "Write the hints, the steps, the notes on the choices and the solution.")...)}
		reqs = append(reqs, anthropic.BetaMessageBatchNewParamsRequest{
			CustomID: q.ID,
			Params: anthropic.BetaMessageBatchNewParamsRequestParams{
				Model:     model,
				MaxTokens: 8000,
				System:    []anthropic.BetaTextBlockParam{{Text: guideWriter, CacheControl: anthropic.NewBetaCacheControlEphemeralParam()}},
				Messages:  msgs,
				OutputConfig: anthropic.BetaOutputConfigParam{
					Effort: anthropic.BetaOutputConfigEffortMedium,
					Format: anthropic.BetaJSONOutputFormatParam{Schema: guideSchema},
				},
			},
		})
	}
	batch, err := c.client.Beta.Messages.Batches.New(ctx, anthropic.BetaMessageBatchNewParams{Requests: reqs})
	if err != nil {
		return nil, nil, apiError(err)
	}
	progress("batch " + batch.ID + " sent; waiting")
	for batch.ProcessingStatus != anthropic.BetaMessageBatchProcessingStatusEnded {
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-time.After(30 * time.Second):
		}
		batch, err = c.client.Beta.Messages.Batches.Get(ctx, batch.ID, anthropic.BetaMessageBatchGetParams{})
		if err != nil {
			return nil, nil, apiError(err)
		}
		progress(fmt.Sprintf("processing %d, done %d, failed %d", batch.RequestCounts.Processing, batch.RequestCounts.Succeeded, batch.RequestCounts.Errored))
	}
	out := map[string]Guide{}
	stream := c.client.Beta.Messages.Batches.ResultsStreaming(ctx, batch.ID, anthropic.BetaMessageBatchResultsParams{})
	defer func() { _ = stream.Close() }()
	for stream.Next() {
		res := stream.Current()
		ok, isOK := res.Result.AsAny().(anthropic.BetaMessageBatchSucceededResult)
		if !isOK {
			progress("no guide for " + res.CustomID + " (" + res.Result.Type + ")")
			continue
		}
		if ok.Message.StopReason != anthropic.BetaStopReasonEndTurn {
			progress("no guide for " + res.CustomID + " (" + string(ok.Message.StopReason) + ")")
			continue
		}
		var g Guide
		if err := json.Unmarshal([]byte(textOf(&ok.Message)), &g); err != nil {
			progress("no guide for " + res.CustomID + " (unreadable)")
			continue
		}
		out[strings.TrimSpace(res.CustomID)] = g
	}
	if err := stream.Err(); err != nil {
		return out, models, errors.Join(errors.New("claude: batch results"), err)
	}
	return out, models, nil
}

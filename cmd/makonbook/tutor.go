package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"

	"github.com/nazacd/makonbook-api/internal/platform/config"
	"github.com/nazacd/makonbook-api/internal/practice"
	"github.com/nazacd/makonbook-api/internal/tutor"
)

const tutorUsage = `
  tutor prepare [<limit>]   make Mako's guides (spec 34) ahead of time for up to <limit> approved
                            questions without one (default 1000), through Claude's batch API at half
                            price; waits for the batch (most end within the hour). Needs
                            ANTHROPIC_API_KEY. Questions with a figure get theirs when first needed
`

func validTutorArgs(args []string) bool {
	if len(args) < 2 || args[1] != "prepare" || len(args) > 3 {
		return false
	}
	if len(args) == 3 {
		n, err := strconv.Atoi(args[2])
		return err == nil && n > 0
	}
	return true
}

func runTutor(ctx context.Context, cfg config.Config, args []string, stdout io.Writer) error {
	if cfg.AnthropicAPIKey == "" {
		return errors.New("ANTHROPIC_API_KEY is needed to make guides")
	}
	limit := 1000
	if len(args) == 3 {
		limit, _ = strconv.Atoi(args[2]) // checked in validTutorArgs
	}
	pool, err := openDB(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	brain := tutor.NewClaude(cfg.AnthropicAPIKey, cfg.TutorEasyModel, cfg.TutorHardModel)
	svc := tutor.New(pool, practice.NewService(pool, nil), brain, cfg.Location, nil)
	n, err := svc.PrepareAll(ctx, limit, func(s string) { fmt.Fprintln(stdout, s) })
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%d guides kept\n", n)
	return nil
}

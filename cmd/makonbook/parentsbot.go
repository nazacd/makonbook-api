package main

import (
	"context"
	"log/slog"

	"github.com/nazacd/makonbook-api/internal/parentbot"
	"github.com/nazacd/makonbook-api/internal/platform/config"
	"github.com/nazacd/makonbook-api/internal/platform/telegram"
)

// parentsBot runs the parents' Telegram bot until stopped (spec 43.4).
func parentsBot(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	if cfg.TelegramParentsToken == "" { // not set up yet: wait, rather than restart over and over
		log.Warn("TELEGRAM_PARENTS_TOKEN not set: the parents' bot is off")
		<-ctx.Done()
		return nil
	}
	pool, err := openDB(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	tg := telegram.New(cfg.TelegramParentsToken)
	if me, err := tg.Me(ctx); err != nil {
		log.Error("parents bot: the token doesn't work", "err", err)
	} else {
		log.Info("parents bot started", "username", me.Username)
	}
	return parentbot.New(pool, tg, log).Run(ctx)
}

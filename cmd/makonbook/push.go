package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/platform/alert"
	"github.com/nazacd/makonbook-api/internal/platform/config"
	"github.com/nazacd/makonbook-api/internal/push"
)

const pushUsage = `
  push run                  send push notifications and write the reminders until stopped: what the
                            worker does for them, on its own
                            (for a machine without the HolliHop settings the worker needs)
  push test <student|teacher|parent> <id> [title] [body]
                            write a test notification for a person (a parent: the child's id); the
                            worker, or "push run", sends it to their phones. Not kept in their list
`

// pushEvery is how often the pusher looks for something to send;
// remindersEvery how often what is told on a clock is looked for.
const (
	pushEvery      = 3 * time.Second
	remindersEvery = 5 * time.Minute
	// What changed under the lessons teachers booked (spec 36.7).
	bookingsEvery = 3 * time.Minute
)

// pushSender is the push service PUSH_PROVIDER names; nil when none.
func pushSender(cfg config.Config, log *slog.Logger) push.Sender {
	switch cfg.PushProvider {
	case "log":
		return push.Log{Logger: log}
	case "expo":
		return &push.Expo{AccessToken: cfg.ExpoAccessToken}
	}
	return nil
}

// newPusher is the pusher as the configuration sets it up.
func newPusher(cfg config.Config, pool *pgxpool.Pool, log *slog.Logger) (*push.Pusher, error) {
	quiet, err := push.ParseQuietHours(cfg.PushQuietHours)
	if err != nil {
		return nil, fmt.Errorf("PUSH_QUIET_HOURS: %w", err)
	}
	var notifier alert.Notifier = alert.Log{Logger: log}
	if cfg.TelegramBotToken != "" {
		notifier = alert.NewTelegram(cfg.TelegramBotToken, cfg.TelegramAlertChatID)
	}
	return &push.Pusher{Pool: pool, Sender: pushSender(cfg, log), Location: cfg.Location, Quiet: quiet, Log: log,
		Alert: func(ctx context.Context, msg string) {
			if err := notifier.Notify(ctx, msg); err != nil {
				log.Error("push: alert", "err", err)
			}
		}}, nil
}

func runPush(ctx context.Context, cfg config.Config, args []string, log *slog.Logger, stdout io.Writer) error {
	pool, err := openDB(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	switch args[1] {
	case "run":
		p, err := newPusher(cfg, pool, log)
		if err != nil {
			return err
		}
		if p.Sender == nil {
			return errors.New("PUSH_PROVIDER is not set: nothing would be sent")
		}
		log.Info("push: sending until stopped", slog.String("provider", cfg.PushProvider), slog.String("quiet_hours", cfg.PushQuietHours))
		go (&push.Reminders{Pool: pool, Location: cfg.Location, Log: log}).Loop(ctx, time.Minute)
		p.Loop(ctx, pushEvery)
		return nil
	default: // test
		kind := args[2]
		if kind != push.KindStudent && kind != push.KindTeacher && kind != push.KindParent {
			return fmt.Errorf("%q isn't student, teacher or parent", kind)
		}
		id, err := strconv.ParseInt(args[3], 10, 32)
		if err != nil {
			return fmt.Errorf("%q isn't an id", args[3])
		}
		n := push.Notice{PersonKind: kind, PersonID: int32(id), Kind: "reminder", Title: "SATMAKON", Body: "A test notification.",
			PushOnly: true, Expires: time.Now().Add(time.Hour)}
		if len(args) > 4 {
			n.Title = args[4]
		}
		if len(args) > 5 {
			n.Body = args[5]
		}
		if kind == push.KindParent {
			n.Kind, n.Link = "office", "/parent/notifications"
		} else {
			n.Link = "/"
		}
		if _, err := push.Notify(ctx, pool, n); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "written for %s %d: %q, %q\nthe worker (or `makonbook push run`) sends it to their phones\n", kind, id, n.Title, n.Body)
		return nil
	}
}

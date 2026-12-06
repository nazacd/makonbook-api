package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"strings"

	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/config"
	"github.com/nazacd/makonbook-api/internal/platform/sms"
)

const smsUsage = `
  sms test <phone>          send a code to an Uzbek number through SMS_PROVIDER, the way sign-up
                            and password reset do, to check the gateway's settings (a real SMS)
`

// smsSender is the gateway SMS_PROVIDER names; nil when none.
func smsSender(cfg config.Config, log *slog.Logger) sms.Sender {
	switch cfg.SMSProvider {
	case "log":
		return sms.Log{Logger: log}
	case "eskiz":
		return &sms.Eskiz{Email: cfg.EskizEmail, Password: cfg.EskizPassword, From: cfg.EskizFrom}
	case "playmobile":
		pm := cfg.PlayMobile
		return &sms.PlayMobile{URL: pm.URL, Login: pm.Login, Password: pm.Password, Originator: pm.Originator,
			TemplateID: pm.TemplateID, Variable: pm.TemplateVariable}
	}
	return nil
}

// runSMS sends one code, as the accounts do, and says what the gateway was given.
func runSMS(ctx context.Context, cfg config.Config, args []string, log *slog.Logger, stdout io.Writer) error {
	sender := smsSender(cfg, log)
	if sender == nil {
		return errors.New("SMS_PROVIDER is not set: no SMS is sent")
	}
	phone, ok := people.NormalizePhone(args[2])
	if !ok || !strings.HasPrefix(phone, "+998") {
		return fmt.Errorf("%q isn't an Uzbek phone number", args[2])
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return err
	}
	code := fmt.Sprintf("%06d", n.Int64())
	msg := sms.Message{Text: strings.ReplaceAll(cfg.SMSText, "{code}", code), Code: code}
	if err := sender.Send(ctx, phone, msg); err != nil {
		return err
	}
	what := fmt.Sprintf("%q", msg.Text)
	if pm := cfg.PlayMobile; cfg.SMSProvider == "playmobile" && pm.TemplateID != "" {
		what = fmt.Sprintf("template %s with %s=%s", pm.TemplateID, pm.TemplateVariable, code)
	}
	fmt.Fprintf(stdout, "%s took the SMS for %s: %s\n", cfg.SMSProvider, phone, what)
	if cfg.SMSProvider == "playmobile" && cfg.PlayMobile.TemplateID == "" {
		// PlayMobile answers 200 for any text and drops an unapproved one later.
		fmt.Fprintln(stdout, "PlayMobile drops a text it hasn't approved without saying so: if nothing arrives within a minute, SMS_TEXT isn't approved (DEPLOY.md, SMS).")
	}
	return nil
}

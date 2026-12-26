// Command makonbook is the MakonBook backend. One binary, several subcommands:
//
//	makonbook serve                      run the HTTP API
//	makonbook worker                     run the HolliHop sync on its schedule
//	makonbook sync full|incremental      run one HolliHop sync now
//	makonbook migrate up|down|status     manage database migrations
//	makonbook reset-password student|teacher <id>
//	makonbook admin …                    admin panel access (see adminUsage)
//	makonbook practice …                 practice tests: import, add, approve-yellow… (see practiceUsage)
//	makonbook vocab import <path>        the word lists (see vocabUsage)
//	makonbook curriculum import|coverage the roadmaps' curriculum (see curriculumUsage)
//	makonbook foundation import|status   the Foundation course (see foundationUsage)
//	makonbook universities import <dir>  the universities (see universitiesUsage)
//	makonbook library import <dir>       the Library's books (see libraryUsage)
//	makonbook gamification backfill      the XP ledger from history (see gamificationUsage)
//	makonbook review-bot                 the teachers' Telegram group review
//	makonbook results import|rematch     the teachers' SAT results (see resultsUsage)
//	makonbook results-bot                the results group's collector
//	makonbook staff load <list.xlsx>     the school's employees (see staffUsage)
//	makonbook parents-bot                the parents' Telegram bot (homework alerts)
//	makonbook demo [remove]              the store reviewers' demo account (see demoUsage)
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
	_ "time/tzdata" // the school time zone must resolve even in a minimal container

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/app"
	"github.com/nazacd/makonbook-api/internal/attendance"
	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/exams"
	"github.com/nazacd/makonbook-api/internal/examtests"
	"github.com/nazacd/makonbook-api/internal/foundation"
	"github.com/nazacd/makonbook-api/internal/gamification"
	"github.com/nazacd/makonbook-api/internal/hollihop"
	"github.com/nazacd/makonbook-api/internal/homework"
	"github.com/nazacd/makonbook-api/internal/lessons"
	"github.com/nazacd/makonbook-api/internal/moderation"
	"github.com/nazacd/makonbook-api/internal/ownhomework"
	"github.com/nazacd/makonbook-api/internal/parents"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/alert"
	"github.com/nazacd/makonbook-api/internal/platform/config"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/platform/logging"
	"github.com/nazacd/makonbook-api/internal/platform/mail"
	"github.com/nazacd/makonbook-api/internal/platform/marker"
	"github.com/nazacd/makonbook-api/internal/platform/migrate"
	"github.com/nazacd/makonbook-api/internal/platform/pdfpages"
	"github.com/nazacd/makonbook-api/internal/platform/postgres"
	"github.com/nazacd/makonbook-api/internal/platform/r2"
	"github.com/nazacd/makonbook-api/internal/platform/render"
	"github.com/nazacd/makonbook-api/internal/platform/telegram"
	"github.com/nazacd/makonbook-api/internal/platform/typeset"
	"github.com/nazacd/makonbook-api/internal/practice"
	"github.com/nazacd/makonbook-api/internal/push"
	"github.com/nazacd/makonbook-api/internal/rating"
	"github.com/nazacd/makonbook-api/internal/roadmap"
	"github.com/nazacd/makonbook-api/internal/satresults"
	"github.com/nazacd/makonbook-api/internal/support"
	hhsync "github.com/nazacd/makonbook-api/internal/sync"
	"github.com/nazacd/makonbook-api/internal/tutor"
)

const usage = `usage: makonbook <command>

commands:
  serve                     run the HTTP API
  worker                    run the HolliHop sync every SYNC_INTERVAL, full nightly at SYNC_FULL_AT
  sync full|incremental [--allow-mass-change]
                            run one HolliHop sync now; --allow-mass-change applies a run
                            the mass-change guard blocked, once you've checked it is real
  review-bot                run the teachers' Telegram group review (TELEGRAM_REVIEW_TOKEN,
                            TELEGRAM_REVIEW_CHAT_ID, RENDERER_URL)
  parents-bot               run the parents' Telegram bot: parents link their number for the
                            homework alerts (TELEGRAM_PARENTS_TOKEN)
  migrate up|down|status    manage database migrations
  healthcheck               exit 0 if the local API answers /readyz (for Docker)
  reset-password student|teacher <id>
                            back to the default password (last 4 digits of the phone),
                            unlock the account and log out everywhere
` + adminUsage + practiceUsage + vocabUsage + curriculumUsage + foundationUsage + universitiesUsage + libraryUsage + gamificationUsage + demoUsage + tutorUsage + smsUsage + resultsUsage + staffUsage + pushUsage

var errUsage = errors.New("invalid usage")

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, errUsage) {
			fmt.Fprint(os.Stderr, usage)
			os.Exit(2)
		}
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) error {
	// Container health probe: needs no configuration beyond HTTP_ADDR.
	if len(args) == 1 && args[0] == "healthcheck" {
		return healthcheck(ctx, getenv("HTTP_ADDR"))
	}
	// One score report, read apart from the results bot (satresults.ReadPDF
	// starts it, with an empty environment).
	if len(args) == 1 && args[0] == satresults.ReadCommand {
		return satresults.ReadChild(os.Stdin, stdout)
	}
	if !validArgs(args) {
		return errUsage
	}

	cfg, err := config.Load(getenv)
	if err != nil {
		return fmt.Errorf("configuration:\n%w", err)
	}
	if args[0] == "worker" || args[0] == "sync" {
		if err := cfg.RequireSync(); err != nil {
			return fmt.Errorf("configuration:\n%w", err)
		}
	}
	log := logging.New(stderr, cfg.LogLevel, cfg.LogFormat)
	slog.SetDefault(log)

	cmd, sub, arg := args[0], "", ""
	if len(args) > 1 {
		sub = args[1]
	}
	if len(args) > 2 {
		arg = args[2]
	}
	switch cmd {
	case "serve":
		return serve(ctx, cfg, log)
	case "worker":
		return worker(ctx, cfg, log)
	case "sync":
		return syncOnce(ctx, cfg, log, hhsync.Mode(sub), len(args) == 3, stdout)
	case "admin":
		return runAdmin(ctx, cfg, args, stdout)
	case "vocab":
		return runVocab(ctx, cfg, args, stdout)
	case "universities":
		return runUniversities(ctx, cfg, args, stdout)
	case "library":
		return runLibrary(ctx, cfg, args, stdout)
	case "gamification":
		return runGamification(ctx, cfg, args, stdout)
	case "curriculum":
		return runCurriculum(ctx, cfg, args, stdout)
	case "foundation":
		return runFoundation(ctx, cfg, args, stdout)
	case "demo":
		return runDemo(ctx, cfg, args, log, stdout)
	case "practice":
		return runPractice(ctx, cfg, args, stdout)
	case "tutor":
		return runTutor(ctx, cfg, args, stdout)
	case "review-bot":
		return reviewBot(ctx, cfg, log)
	case "results":
		return runResults(ctx, cfg, args, stdout)
	case "results-bot":
		return resultsBot(ctx, cfg, log)
	case "staff":
		return runStaff(ctx, cfg, args, stdout)
	case "parents-bot":
		return parentsBot(ctx, cfg, log)
	case "sms":
		return runSMS(ctx, cfg, args, log, stdout)
	case "push":
		return runPush(ctx, cfg, args, log, stdout)
	case "reset-password":
		id, _ := strconv.ParseInt(arg, 10, 32) // validated in validArgs
		return resetPassword(ctx, cfg, sub, int32(id), stdout)
	default:
		return runMigrate(ctx, cfg, sub, stdout)
	}
}

// validArgs checks the command line before configuration is loaded, so a
// typo gets the usage text rather than a "DATABASE_URL is required" error.
func validArgs(args []string) bool {
	switch {
	case len(args) == 1 && (args[0] == "serve" || args[0] == "worker" || args[0] == "review-bot" || args[0] == "results-bot" || args[0] == "parents-bot"):
		return true
	case len(args) == 2 && args[0] == "migrate":
		return args[1] == "up" || args[1] == "down" || args[1] == "status"
	case len(args) == 3 && args[0] == "reset-password":
		_, err := strconv.ParseInt(args[2], 10, 32)
		return (args[1] == people.KindStudent || args[1] == people.KindTeacher) && err == nil
	case len(args) >= 2 && args[0] == "admin":
		return validAdminArgs(args)
	case len(args) >= 2 && args[0] == "practice":
		return validPracticeArgs(args)
	case len(args) >= 2 && args[0] == "vocab":
		return validVocabArgs(args)
	case len(args) >= 2 && args[0] == "tutor":
		return validTutorArgs(args)
	case len(args) >= 2 && args[0] == "results":
		return validResultsArgs(args)
	case len(args) >= 2 && args[0] == "staff":
		return validStaffArgs(args)
	case len(args) == 3 && (args[0] == "universities" || args[0] == "library"):
		return args[1] == "import"
	case len(args) == 2 && args[0] == "gamification":
		return args[1] == "backfill"
	case len(args) >= 2 && args[0] == "push":
		return (len(args) == 2 && args[1] == "run") || (len(args) >= 4 && len(args) <= 6 && args[1] == "test")
	case len(args) == 3 && args[0] == "sms":
		return args[1] == "test"
	case len(args) >= 2 && args[0] == "curriculum":
		return validCurriculumArgs(args)
	case len(args) >= 2 && args[0] == "foundation":
		return validFoundationArgs(args)
	case len(args) >= 1 && args[0] == "demo":
		return validDemoArgs(args)
	case (len(args) == 2 || len(args) == 3) && args[0] == "sync":
		modeOK := args[1] == string(hhsync.ModeFull) || args[1] == string(hhsync.ModeIncremental)
		return modeOK && (len(args) == 2 || args[2] == "--allow-mass-change")
	}
	return false
}

// openDB connects and refuses to continue against an outdated schema: deploys
// run `makonbook migrate up` first, so pending migrations mean a broken deploy.
func openDB(ctx context.Context, cfg config.Config) (*pgxpool.Pool, error) {
	pool, err := postgres.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	pending, err := migrate.HasPending(ctx, pool)
	if err == nil && pending {
		err = errors.New("database has pending migrations; run `makonbook migrate up` first")
	}
	if err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// foundationMarkCache is how many marks of typed answers the API keeps.
const foundationMarkCache = 20000

func serve(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	pool, err := openDB(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()

	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}
	deps := app.Deps{Ctx: ctx, Pool: pool, Log: log, Location: cfg.Location, TrustProxy: cfg.TrustProxy, SecureCookies: cfg.Env == config.EnvProduction,
		ContactEmail: cfg.ContactEmail, PrivacyURL: cfg.PrivacyURL,
		HolliHopWriteEnabled: cfg.HolliHopWriteEnabled,
		FoundationV2:         cfg.FoundationV2,
		FoundationMarker:     marker.New(cfg.FoundationMarkerURL, foundationMarkCache),
		AdminHost:            cfg.AdminHost,
		Push:                 cfg.PushProvider != "",
	}
	if cfg.R2Endpoint != "" {
		deps.Figures = &r2.Client{Endpoint: cfg.R2Endpoint, Bucket: cfg.R2Bucket, Region: cfg.R2Region,
			AccessKey: cfg.R2AccessKeyID, SecretKey: cfg.R2SecretAccessKey}
	} else {
		log.Warn("R2_* not set: the practice editor shows no images")
	}
	if cfg.R2UploadsBucket != "" {
		deps.Uploads = &r2.Client{Endpoint: cfg.R2UploadsEndpoint, Bucket: cfg.R2UploadsBucket, Region: cfg.R2Region,
			AccessKey: cfg.R2UploadsAccessKeyID, SecretKey: cfg.R2UploadsSecretAccessKey}
	} else {
		log.Warn("R2_UPLOADS_* not set: editors can't upload images")
	}
	if cfg.RendererURL != "" {
		deps.Renderer = &render.Browser{URL: cfg.RendererURL}
	} else {
		log.Warn("RENDERER_URL not set: no question pictures")
	}
	if cfg.HolliHopBaseURL != "" && cfg.HolliHopAuthKey != "" {
		hh := hollihop.New(cfg.HolliHopBaseURL, cfg.HolliHopAuthKey)
		deps.HolliHop, deps.Results, deps.School = hh, hh, hh
	} else {
		log.Warn("HOLLIHOP_BASE_URL/HOLLIHOP_AUTHKEY not set: admin sign-in is unavailable")
	}
	if cfg.TelegramBotToken != "" {
		deps.Notifier = alert.NewTelegram(cfg.TelegramBotToken, cfg.TelegramAlertChatID)
	} else {
		log.Warn("TELEGRAM_BOT_TOKEN not set: parents' reports are only in the admin panel and the log")
	}
	// Claude checks the names of SAT certificates (spec 37.3).
	if cfg.AnthropicAPIKey != "" && deps.Results != nil {
		deps.ResultNames = satresults.NewClaudeNames(cfg.AnthropicAPIKey, cfg.SATNameModel)
	}
	// The automatic check of what students write (spec 33).
	if cfg.AnthropicAPIKey != "" {
		checker := moderation.NewClaude(cfg.AnthropicAPIKey, cfg.ModerationModel)
		mod := moderation.New(pool, checker, checker.Model(), cfg.Location, log)
		mod.DailyLimit = cfg.ModerationDailyLimit
		if deps.Notifier != nil {
			mod.Alert = deps.Notifier.Notify
		}
		if cfg.AdminHost != "" {
			mod.AlertLink = "https://" + cfg.AdminHost + "/arena"
		}
		deps.Moderation = mod
		log.Info("moderation on", "model", checker.Model(), "daily_limit", cfg.ModerationDailyLimit)
		// One harmless check at start, so a wrong key or model shows in the log
		// at once rather than as texts going through unchecked.
		go func() {
			pctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			if v, err := checker.Check(pctx, moderation.Input{Kind: moderation.KindChat, Where: moderation.WhereGlobal, Text: "Good luck in the cup, everyone!"}); err != nil {
				log.Error("moderation: the check doesn't work; texts go through unchecked until it does", "err", err)
			} else if !v.Allowed {
				log.Warn("moderation: the start-up check flagged a harmless text", "category", v.Category, "reason", v.Reason)
			} else {
				log.Info("moderation: ready")
			}
		}()
	} else {
		log.Warn("ANTHROPIC_API_KEY not set: what students write isn't checked")
	}
	// Mako the tutor (spec 34).
	if cfg.AnthropicAPIKey != "" && !cfg.TutorOff {
		brain := tutor.NewClaude(cfg.AnthropicAPIKey, cfg.TutorEasyModel, cfg.TutorHardModel)
		deps.TutorBrain = brain
		deps.TutorDailyLimit, deps.TutorSchoolLimit = cfg.TutorDailyLimit, cfg.TutorSchoolLimit
		deps.TutorRemixLimit, deps.TutorRemixDays = cfg.TutorRemixLimit, cfg.TutorRemixDays
		easy, hard := brain.Models()
		log.Info("tutor on", "easy_and_medium", easy, "hard", hard, "daily_limit", cfg.TutorDailyLimit, "school_limit", cfg.TutorSchoolLimit,
			"remixes", cfg.TutorRemixLimit, "remix_days", cfg.TutorRemixDays)
	} else {
		log.Warn("tutor off: ANTHROPIC_API_KEY not set, or TUTOR=off")
	}
	// The examiners' test library (spec 40.5): its PDFs and imports.
	deps.ExamTests = examTests(cfg, pool, log)
	deps.HomeworkImports = cfg.AnthropicAPIKey != ""
	// Accounts (spec 21): sign-up and reset by SMS code, Google sign-in.
	deps.SMS = smsSender(cfg, log)
	deps.SMSText = cfg.SMSText
	if deps.SMS == nil {
		log.Info("SMS_PROVIDER not set: no sign-up or password reset by SMS")
	}
	// The homework check's parent alerts (spec 43.4): the app always; SMS
	// with PARENT_SMS=on; the bot with its token.
	deps.HomeworkChannels = homework.Channels{SMS: cfg.ParentSMS && deps.SMS != nil, Telegram: cfg.TelegramParentsToken != ""}
	if !deps.HomeworkChannels.SMS {
		log.Info("PARENT_SMS not on: homework alerts go without SMS")
	}
	switch cfg.SMTPHost {
	case "":
		log.Info("SMTP_HOST not set: sign-up can't start with an email")
	case "log":
		deps.Mail = mail.Log{Logger: log}
	default:
		deps.Mail = &mail.SMTP{Host: cfg.SMTPHost, Port: cfg.SMTPPort, Username: cfg.SMTPUsername, Password: cfg.SMTPPassword, From: cfg.MailFrom}
	}
	if cfg.TelegramClientID != "" {
		deps.Telegram = &auth.TelegramConfig{ClientID: cfg.TelegramClientID, ClientSecret: cfg.TelegramClientSecret, WebOrigin: cfg.WebOrigin}
	}
	if cfg.GoogleClientID != "" {
		deps.Google = &auth.GoogleConfig{ClientID: cfg.GoogleClientID, ClientSecret: cfg.GoogleClientSecret, WebOrigin: cfg.WebOrigin}
	}
	if len(cfg.AppleClientIDs) > 0 {
		key := appleKey(cfg, log)
		if key == nil {
			log.Info("no Apple key: a deleted account's Sign in with Apple isn't revoked at Apple")
		}
		deps.Apple = &auth.AppleConfig{ClientIDs: cfg.AppleClientIDs, Key: key}
	}

	handler := app.Handler(deps)
	return httpx.Serve(ctx, ln, handler, log, cfg.ShutdownTimeout)
}

// appleKey is the owner's key for Sign in with Apple (spec 21.9); nil: not
// set, or damaged, which the log says and which stops nothing else.
func appleKey(cfg config.Config, log *slog.Logger) *auth.AppleKey {
	if cfg.ApplePrivateKey == "" {
		return nil
	}
	k, err := auth.ParseAppleKey(cfg.ApplePrivateKey)
	if err != nil {
		log.Error("APPLE_PRIVATE_KEY can't be used", "err", err)
		return nil
	}
	return &auth.AppleKey{TeamID: cfg.AppleTeamID, KeyID: cfg.AppleKeyID, Private: k}
}

func newRunner(cfg config.Config, pool *pgxpool.Pool, log *slog.Logger) *hhsync.Runner {
	var notifier alert.Notifier = alert.Log{Logger: log}
	if cfg.TelegramBotToken != "" {
		notifier = alert.NewTelegram(cfg.TelegramBotToken, cfg.TelegramAlertChatID)
	}
	return &hhsync.Runner{
		Source:   hollihop.New(cfg.HolliHopBaseURL, cfg.HolliHopAuthKey),
		Pool:     pool,
		Notifier: notifier,
		Location: cfg.Location,
		Guard:    hhsync.DefaultGuard,
		Log:      log,
	}
}

// homeworkService is the homework check as the worker runs it (spec 43):
// the managers told of clashes and failed alerts, the absences told, the
// alerts sent by SMS (PARENT_SMS=on: homework; PARENT_SMS_ABSENCE=on:
// absences) and by the parents' bot (TELEGRAM_PARENTS_TOKEN).
func homeworkService(cfg config.Config, pool *pgxpool.Pool, log *slog.Logger) *homework.Service {
	var notifier alert.Notifier = alert.Log{Logger: log}
	if cfg.TelegramBotToken != "" {
		notifier = alert.NewTelegram(cfg.TelegramBotToken, cfg.TelegramAlertChatID)
	}
	adminURL := ""
	if cfg.AdminHost != "" {
		adminURL = "https://" + cfg.AdminHost
	}
	svc := homework.NewService(pool, cfg.Location, log).WithNotifier(notifier, adminURL)
	sender := smsSender(cfg, log)
	if cfg.ParentSMS && sender != nil {
		svc.WithSMS(homework.KindHomework, sender, cfg.PlayMobileParentTemplate, cfg.ParentSMSLang)
	}
	if cfg.ParentSMSAbsence && sender != nil {
		svc.WithSMS(homework.KindAbsence, sender, cfg.PlayMobileAbsenceTemplate, cfg.ParentSMSLang)
	}
	svc.WithChannels(homework.Channels{SMS: cfg.ParentSMS && sender != nil, AbsenceSMS: cfg.ParentSMSAbsence && sender != nil,
		Telegram: cfg.TelegramParentsToken != ""})
	if cfg.TelegramParentsToken != "" {
		svc.WithTelegram(telegram.New(cfg.TelegramParentsToken))
	}
	return svc
}

func worker(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	pool, err := openDB(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()

	log.Info("sync worker started",
		slog.Duration("interval", cfg.SyncInterval),
		slog.Duration("full_at", cfg.SyncFullAt),
		slog.String("time_zone", cfg.Location.String()))
	// Attendance sessions nobody finished close on their own (spec 8.1), and
	// finished attendance is written back to HolliHop (8.6; dry run unless
	// HOLLIHOP_WRITE_ENABLED).
	go attendance.NewService(pool, lessons.NewService(pool, cfg.Location)).FinishLoop(ctx, time.Minute, log)
	writer := &attendance.Writer{
		Pool:          pool,
		HolliHop:      hollihop.New(cfg.HolliHopBaseURL, cfg.HolliHopAuthKey),
		Enabled:       cfg.HolliHopWriteEnabled,
		AbsentPayable: cfg.HolliHopAbsentPayable,
		Log:           log,
	}
	go writer.Loop(ctx, 30*time.Second)
	// Every student has a parent code (spec 12): new students get theirs.
	go func() {
		svc := parents.NewService(pool, people.NewDirectory(pool), nil, alert.Log{Logger: log}, "")
		for {
			if n, err := svc.EnsureCodes(ctx); err != nil && ctx.Err() == nil {
				log.Error("parents: codes", "err", err)
			} else if n > 0 {
				log.Info("parents: codes given", "students", n)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Hour):
			}
		}
	}()
	// Ended competitions get their podium XP (spec 27), once.
	go func() {
		xp := gamification.NewService(pool, cfg.Location, log).Hook()
		svc := roadmap.NewService(pool, practice.NewService(pool, nil), nil).WithXP(xp)
		for {
			if n, err := svc.SettleCompetitions(ctx, time.Now()); err != nil && ctx.Err() == nil {
				log.Error("competitions: settle", "err", err)
			} else if n > 0 {
				log.Info("competitions: settled", "competitions", n)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Minute):
			}
		}
	}()
	// Every group of a live course gets its lesson flow stored, seeded once
	// from the old count when it should be (spec 42.3): first as the worker
	// starts after the migration, then for groups that appear later.
	go func() {
		svc := foundation.NewService(pool).WithLocation(cfg.Location)
		for {
			if made, seeded, err := svc.SeedFlows(ctx); err != nil && ctx.Err() == nil {
				log.Error("courses: seed flows", "err", err)
			} else if made > 0 {
				log.Info("courses: flows stored", "groups", made, "seeded", seeded)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Hour):
			}
		}
	}()
	// The homework checks of the day, closed after it, and the parent
	// alerts sent (spec 43); the support teachers' clashes after each sync.
	hw := homeworkService(cfg, pool, log)
	hwCtx, stopHW := context.WithCancel(ctx)
	hwDone := make(chan struct{})
	go func() {
		defer close(hwDone)
		hw.Loop(hwCtx, 30*time.Second)
	}()
	// An alert being sent when the worker stops is sent and recorded first,
	// before the pool closes (compose gives the worker the time).
	defer func() {
		stopHW()
		<-hwDone
	}()
	// Exams' scheduled publications and the students' reminders (spec 35).
	go exams.NewService(pool, cfg.Location, log).Loop(ctx, 5*time.Minute, log)
	// The test library's imports and PDFs (spec 40.5).
	go examTests(cfg, pool, log).Loop(ctx)
	var notifier alert.Notifier = alert.Log{Logger: log}
	if cfg.TelegramBotToken != "" {
		notifier = alert.NewTelegram(cfg.TelegramBotToken, cfg.TelegramAlertChatID)
	}
	adminURL := ""
	if cfg.AdminHost != "" {
		adminURL = "https://" + cfg.AdminHost
	}
	// The PDFs teachers upload as homework, and the reminder to give homework
	// (spec 46).
	{
		own := ownHomework(cfg, pool, log).WithAlerts(notifier, adminURL)
		go own.ImportLoop(ctx) // two at a time, so one long PDF doesn't hold up the rest
		go own.ImportLoop(ctx)
		go own.RemindLoop(ctx, time.Minute)
	}
	// The rating's day (spec 29.7 on) and week (29.12): what is due, the fines
	// for what closed, the admins' summary and the teachers' evening reminder.
	{
		go rating.NewService(pool).WithLocation(cfg.Location).OpsLoop(ctx, 10*time.Minute, cfg.Location, notifier, adminURL, log)
	}
	// What the notifications table holds goes to people's phones (spec 37).
	if p, err := newPusher(cfg, pool, log); err != nil {
		return err
	} else {
		if p.Sender == nil {
			log.Info("PUSH_PROVIDER not set: no push notifications")
		}
		go p.Loop(ctx, pushEvery)
	}
	// What is told on a clock: work due soon, a class or a support lesson
	// about to begin, a streak about to break (spec 37.8).
	go (&push.Reminders{Pool: pool, Location: cfg.Location, Log: log}).Loop(ctx, remindersEvery)
	// Old sign-up codes and tickets go (spec 21).
	go func() {
		for {
			if n, err := auth.CleanUp(ctx, pool, time.Now()); err != nil && ctx.Err() == nil {
				log.Error("accounts: clean up", "err", err)
			} else if n > 0 {
				log.Info("accounts: old codes and tickets deleted", "rows", n)
			}
			// The automatic check's old records go too (spec 33).
			if n, err := moderation.Prune(ctx, pool); err != nil && ctx.Err() == nil {
				log.Error("moderation: prune", "err", err)
			} else if n > 0 {
				log.Info("moderation: old checks deleted", "rows", n)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Hour):
			}
		}
	}()
	// The admins hear once a day how many texts wait for a person (spec 45.2).
	go func() {
		var notifier alert.Notifier = alert.Log{Logger: log}
		if cfg.TelegramBotToken != "" {
			notifier = alert.NewTelegram(cfg.TelegramBotToken, cfg.TelegramAlertChatID)
		}
		link := ""
		if cfg.AdminHost != "" {
			link = "https://" + cfg.AdminHost + "/arena"
		}
		for {
			if n, err := moderation.TellWaiting(ctx, pool, time.Now().In(cfg.Location), notifier.Notify, link); err != nil && ctx.Err() == nil {
				log.Error("moderation: tell of the waiting texts", "err", err)
			} else if n > 0 {
				log.Info("moderation: told of the waiting texts", "texts", n)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Minute):
			}
		}
	}()
	// Deleted accounts' Sign in with Apple is revoked at Apple (spec 21.9).
	if key := appleKey(cfg, log); key != nil {
		go auth.NewAppleRevoker(pool, *key, "", log).Loop(ctx, time.Minute)
	}
	// The demo account for app store reviewers, kept current daily.
	if cfg.DemoPassword != "" {
		go demoLoop(ctx, cfg, pool, log)
	}
	// Tests whose questions are all approved are published (spec 9.5).
	if cfg.R2UploadsBucket != "" {
		go publishingService(cfg, pool).PublishLoop(ctx, 5*time.Minute, log)
	} else {
		log.Warn("R2_UPLOADS_* not set: practice tests aren't published")
	}
	// What changed under the lessons teachers booked with support teachers
	// (spec 36.7): looked at every few minutes, and after each sync.
	bookings := support.NewService(pool, cfg.Location, log)
	go bookings.Loop(ctx, bookingsEvery)
	runner := newRunner(cfg, pool, log)
	runner.AfterRun = func(ctx context.Context) {
		if n, err := bookings.TellProblems(ctx); err != nil && ctx.Err() == nil {
			log.Error("support: changes under booked lessons", "err", err)
		} else if n > 0 {
			log.Info("support: told of changes under booked lessons", "bookings", n)
		}
		if n, err := hw.ScanClashes(ctx); err != nil && ctx.Err() == nil {
			log.Error("homework: support teachers' clashes", "err", err)
		} else if n > 0 {
			log.Info("homework: new clashes told", "clashes", n)
		}
	}
	return runner.Loop(ctx, cfg.SyncInterval, cfg.SyncFullAt)
}

// examTests is the test library with the uploads bucket for its files, SAT
// MAKON's for the old variants' figures, the typesetter and Claude, each
// when configured.
func examTests(cfg config.Config, pool *pgxpool.Pool, log *slog.Logger) *examtests.Service {
	var store examtests.Store
	if cfg.R2UploadsBucket != "" {
		store = &r2.Client{Endpoint: cfg.R2UploadsEndpoint, Bucket: cfg.R2UploadsBucket, Region: cfg.R2Region,
			AccessKey: cfg.R2UploadsAccessKeyID, SecretKey: cfg.R2UploadsSecretAccessKey, HTTP: &http.Client{Timeout: 3 * time.Minute}}
	}
	var bank examtests.Bank
	if cfg.R2Endpoint != "" {
		bank = &r2.Client{Endpoint: cfg.R2Endpoint, Bucket: cfg.R2Bucket, Region: cfg.R2Region,
			AccessKey: cfg.R2AccessKeyID, SecretKey: cfg.R2SecretAccessKey}
	}
	var ts *typeset.Client
	if cfg.TypesetterURL != "" {
		ts = &typeset.Client{URL: cfg.TypesetterURL}
	}
	svc := examtests.NewService(pool, store, bank, ts, log)
	if cfg.AnthropicAPIKey != "" {
		svc.WithReader(examtests.NewClaude(cfg.AnthropicAPIKey, cfg.ExamImportModel))
	}
	return svc
}

// ownHomework is teachers' own homework as the worker needs it: it reads
// their PDFs when there is a key and the uploads bucket, with the typesetter
// where it answers and in this process where it doesn't.
func ownHomework(cfg config.Config, pool *pgxpool.Pool, log *slog.Logger) *ownhomework.Service {
	var store ownhomework.Store
	if cfg.R2UploadsBucket != "" {
		store = &r2.Client{Endpoint: cfg.R2UploadsEndpoint, Bucket: cfg.R2UploadsBucket, Region: cfg.R2Region,
			AccessKey: cfg.R2UploadsAccessKeyID, SecretKey: cfg.R2UploadsSecretAccessKey, HTTP: &http.Client{Timeout: 3 * time.Minute}}
	}
	svc := ownhomework.NewService(pool, store, cfg.Location, log)
	if cfg.AnthropicAPIKey == "" {
		return svc
	}
	tools := &pdfpages.Tools{Builtin: &pdfpages.Builtin{}}
	if cfg.TypesetterURL != "" {
		tools.Typesetter = &typeset.Client{URL: cfg.TypesetterURL}
	}
	return svc.WithReader(examtests.NewClaude(cfg.AnthropicAPIKey, "").ForHomework(cfg.HomeworkAIModel), tools)
}

func syncOnce(ctx context.Context, cfg config.Config, log *slog.Logger, mode hhsync.Mode, allowMassChange bool, stdout io.Writer) error {
	pool, err := openDB(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()

	rep, err := newRunner(cfg, pool, log).Run(ctx, mode, hhsync.Options{AllowMassChange: allowMassChange})
	if rep.RunID != 0 {
		out, _ := json.MarshalIndent(summary(rep), "", "  ")
		fmt.Fprintln(stdout, string(out))
	}
	return err
}

// summary is the human-facing part of a report: counts, not id lists.
func summary(r hhsync.Report) map[string]any {
	p := r.People
	parentPhones := map[string]any{"kept": p.ParentPhones, "dropped": p.ParentPhonesDropped, "students_without_the_field": p.ParentsNotSent}
	if n := p.ParentPhonesSystem; n != nil {
		parentPhones["allow_system_messages"] = map[string]int{"yes": n.Allowed, "no": n.NotAllowed, "not_said": n.NotSaid}
	}
	if r.Parents != "" {
		parentPhones["warning"] = r.Parents
	}
	return map[string]any{
		"run_id":   r.RunID,
		"mode":     r.Mode,
		"status":   r.Status,
		"duration": r.Duration.Round(1e6).String(),
		"fetched":  r.Fetched,
		"skipped":  len(r.Skipped),
		"students": map[string]int{
			"active_before": p.ActiveStudentsBefore, "active": p.ActiveStudents,
			"deactivated": len(p.DeactivatedStudents), "reactivated": len(p.ReactivatedStudents),
			"missing_from_hollihop": p.StudentsMissing,
		},
		"teachers": map[string]int{
			"active_before": p.ActiveTeachersBefore, "active": p.ActiveTeachers,
			"deactivated": len(p.DeactivatedTeachers), "reactivated": len(p.ReactivatedTeachers),
		},
		"groups":          map[string]int{"total": p.Groups, "removed": p.GroupsRemoved, "schedule_items": p.ScheduleItems},
		"enrollments":     p.Enrollments,
		"login_phones":    p.LoginPhones,
		"parent_phones":   parentPhones,
		"open_issues":     p.Issues,
		"issues_resolved": p.IssuesResolved,
	}
}

func resetPassword(ctx context.Context, cfg config.Config, kind string, id int32, stdout io.Writer) error {
	pool, err := openDB(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()

	svc := auth.NewService(pool, people.NewDirectory(pool), auth.NewHasher())
	p, err := svc.ResetToDefault(ctx, kind, id)
	if errors.Is(err, people.ErrNotFound) {
		return fmt.Errorf("no %s with id %d", kind, id)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Password of %s %d (%s %s) reset to the default.\n", kind, id, p.LastName, p.FirstName)
	switch {
	case p.Registered:
		fmt.Fprintln(stdout, "Note: they signed up themselves, so there is no default password: they choose a new one with \"Forgot your password?\" (a code by SMS), or sign in with Google.")
	case p.LoginPhone == "":
		fmt.Fprintln(stdout, "Note: they have no valid login phone, so the default password can't be used until their number is fixed in HolliHop.")
	}
	if !p.Active {
		fmt.Fprintln(stdout, "Note: they are not active, so they can't log in at all.")
	}
	return nil
}

// healthcheck asks the API on this machine whether it is ready. The
// production image has no shell or curl, so Docker's HEALTHCHECK runs this.
func healthcheck(ctx context.Context, addr string) error {
	if addr == "" {
		addr = ":8080"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("HTTP_ADDR %q: %w", addr, err)
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+"/readyz", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("readyz: status %d", resp.StatusCode)
	}
	return nil
}

func runMigrate(ctx context.Context, cfg config.Config, cmd string, stdout io.Writer) error {
	pool, err := postgres.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	switch cmd {
	case "up":
		return migrate.Up(ctx, pool, stdout)
	case "down":
		return migrate.Down(ctx, pool, stdout)
	default:
		return migrate.Status(ctx, pool, stdout)
	}
}

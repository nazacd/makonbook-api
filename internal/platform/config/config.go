// Package config loads process configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	EnvDevelopment = "development"
	EnvProduction  = "production"
)

// Config holds settings shared by every subcommand.
type Config struct {
	Env             string
	HTTPAddr        string
	DatabaseURL     string
	LogLevel        slog.Level
	LogFormat       string // "text" or "json"
	ShutdownTimeout time.Duration
	// TrustProxy: the API runs behind a reverse proxy (the edge nginx) and may take the
	// client IP from X-Forwarded-For. Never enable without a proxy in front.
	TrustProxy bool

	// Location is the school's time zone; it decides what "today" means for
	// schedules and enrollments.
	Location *time.Location

	// HolliHop sync (required only by the worker and sync commands; see
	// RequireSync).
	HolliHopBaseURL string
	HolliHopAuthKey string
	SyncInterval    time.Duration // between incremental runs
	SyncFullAt      time.Duration // local time of day for the nightly full run

	// Attendance write-back to HolliHop (spec 8.6). Off by default: the
	// writer only records what it would send ("dry run") until an admin has
	// watched one real lesson go through.
	HolliHopWriteEnabled bool
	// HolliHopAbsentPayable sends Payable=true with absences instead of
	// leaving billing untouched — only if the test lesson shows HolliHop
	// would otherwise leave absences unbilled (spec D17). Never false.
	HolliHopAbsentPayable bool

	// FoundationV2 serves the Foundation course (spec 41) to the apps. Off
	// by default until the course is checked on staging; the import command
	// works either way.
	FoundationV2 bool
	// FoundationMarkerURL is the marker's address (spec 41.7: the service
	// that marks typed maths answers, built on the server from the private
	// curriculum repository), e.g. http://satmakon-marker:8000. Empty: the
	// course's practice answers 503 marker_unavailable (but plain numbers,
	// which the API marks itself).
	FoundationMarkerURL string

	// AdminHost is the host name the admin panel is served on (e.g.
	// admin.makonbook.uz); empty serves no panel. On that host only the
	// panel and /v1/admin/* are reachable.
	AdminHost string

	// Optional Telegram alerts for sync failures. Both or neither.
	// R2 (read only): SAT MAKON's bucket holding question figures and
	// screenshots, shown to practice editors. Optional; without it the
	// editor shows no images.
	R2Endpoint, R2Bucket, R2Region, R2AccessKeyID, R2SecretAccessKey string
	// R2 uploads: MakonBook's own bucket, where editors' images go (read and
	// write). Optional; without it editors can't upload images. The endpoint
	// defaults to R2_ENDPOINT_URL (the same Cloudflare account).
	R2UploadsEndpoint, R2UploadsBucket, R2UploadsAccessKeyID, R2UploadsSecretAccessKey string

	// RendererURL is the DevTools address of the headless Chrome that draws
	// question pictures (the renderer container), e.g. ws://renderer:9222.
	// Optional; without it there are no pictures.
	RendererURL string
	// TypesetterURL is the typesetter's address (cmd/typesetter: LaTeX, PDF
	// pages, SVG), which makes the exam tests' PDFs (spec 40.5); empty: no
	// PDFs, no imports.
	TypesetterURL string

	TelegramBotToken    string
	TelegramAlertChatID string

	// The teachers' group review bot (makonbook review-bot): its own bot
	// (from @BotFather) and the group it posts to. Without the group's ID
	// the bot only logs the groups it is in, so it can be found.
	TelegramReviewToken  string
	TelegramReviewChatID int64

	// The results group's collector (makonbook results-bot, spec 37.5): its
	// own bot, the group, and the topics it leaves alone (by thread ID).
	TelegramResultsToken      string
	TelegramResultsChatID     int64
	TelegramResultsSkipTopics []int64

	// The parents' Telegram bot (makonbook parents-bot, spec 43.4): its own
	// bot from @BotFather (a secret). Empty: no bot, alerts by SMS and the
	// app only.
	TelegramParentsToken string
	// The homework alerts' SMS (spec 43.4), through SMS_PROVIDER: off until
	// PARENT_SMS=on (texts approved with the gateway); ParentSMSLang uz
	// (default), ru or both; PlayMobileParentTemplate, a Playmobile template
	// of the alert ({name}, {subject}, {date}), else the text is sent as it is.
	// ParentSMSAbsence (PARENT_SMS_ABSENCE=on, off by default) sends an SMS
	// of each absence too, with a template of its own.
	ParentSMS                 bool
	ParentSMSAbsence          bool
	ParentSMSLang             string
	PlayMobileParentTemplate  string
	PlayMobileAbsenceTemplate string

	// DemoPassword is the password of the demo accounts store reviewers sign
	// in with (internal/demo; demo.student and demo.teacher). Secret.
	// Optional: without it there are no demo accounts.
	DemoPassword string

	// Accounts (spec 21). SMSProvider sends the codes of sign-up, proving a
	// phone and password reset: "" (none by SMS), "log" (development only:
	// the code goes to the log), "eskiz" (Eskiz.uz, with ESKIZ_EMAIL and
	// ESKIZ_PASSWORD, a secret) or "playmobile" (smsxabar.uz, the old
	// MakonBook's gateway, with the old app's PLAYMOBILE_* settings:
	// PLAYMOBILE_PASSWORD is a secret). SMSText is the message, with {code};
	// both gateways send only texts they approved, unless PlayMobile has a
	// template id (its approved template, with the code in its variable).
	SMSProvider                          string
	EskizEmail, EskizPassword, EskizFrom string
	PlayMobile                           PlayMobileConfig
	SMSText                              string
	// Push notifications (spec 39). PushProvider: "" (nothing is sent),
	// "log" (development: to the log) or "expo" (Expo's push service).
	// ExpoAccessToken (a secret) is needed only when the Expo project has
	// "enhanced security" on. PushQuietHours, like "22:00-07:00" in the
	// school's time zone ("off": none): what can wait is pushed when they end.
	PushProvider, ExpoAccessToken, PushQuietHours string
	// Google sign-in: the OAuth client's id and secret (a secret); both or
	// neither. It needs WebOrigin, the web app's origin (e.g.
	// https://sat.makonbook.uz), which serves /v1/ from this API: Google sends
	// people back to WebOrigin + /v1/auth/google/callback.
	GoogleClientID, GoogleClientSecret string
	WebOrigin                          string
	// Email codes (sign-up starts with an email or Google): SMTPHost empty
	// is off, "log" writes the code to the log (development only); otherwise
	// the mail server, SMTPPort 587 (STARTTLS) or 465 (TLS), with
	// SMTPUsername and SMTPPassword (a secret) if it wants a login, and
	// MailFrom, e.g. "SATMAKON <no-reply@makonbook.uz>".
	SMTPHost, SMTPUsername, SMTPPassword, MailFrom string
	SMTPPort                                       int
	// Telegram sign-in (OpenID Connect): the client id and secret from
	// @BotFather → the bot → Login Widget (the secret is a secret); both or
	// neither. It needs WebOrigin, like Google.
	TelegramClientID, TelegramClientSecret string
	// Sign in with Apple (the phone app on iPhones): the app's bundle id
	// (uz.makonbook.app), which Apple's identity tokens are for. Several,
	// comma-separated, if more than one build signs in. Empty is off.
	AppleClientIDs []string
	// The owner's key for Sign in with Apple, which revokes a deleted
	// account's sign-in at Apple: the team's id, the key's id and the .p8
	// file (a secret), all or none. None: accounts are deleted without that.
	AppleTeamID, AppleKeyID, ApplePrivateKey string

	// ContactEmail is the address in the app's rules and privacy pages;
	// empty: left out. PrivacyURL is the privacy policy (DefaultPrivacyURL).
	ContactEmail, PrivacyURL string

	// The automatic check of what students write (spec 33): Claude, with
	// ANTHROPIC_API_KEY (a secret). Empty: off, nothing is checked.
	// ModerationModel is the model (default claude-haiku-5-5; claude-opus-5-5
	// judges hard cases better at about forty times the price);
	// ModerationDailyLimit caps the checks a day (0: no cap).
	AnthropicAPIKey      string
	ModerationModel      string
	ModerationDailyLimit int

	// SATNameModel checks a certificate's name against a HolliHop student's
	// when they are less than 95% alike (spec 37.3), with ANTHROPIC_API_KEY;
	// empty is claude-haiku-5-5.
	SATNameModel string

	// ReportFixModel fixes the question reports the teachers' group finds
	// genuine (spec 9.6), with ANTHROPIC_API_KEY; empty is claude-opus-5-5.
	ReportFixModel string

	// ExamImportModel reads, redraws and solves the exam tests the examiners
	// import (spec 40.5), with ANTHROPIC_API_KEY; empty is examtests.DefaultModel.
	ExamImportModel string
	// HomeworkImportModel reads and solves the PDFs teachers upload as
	// homework (spec 46); empty: as ExamImportModel.
	HomeworkImportModel string

	// Mako the tutor (spec 34), on with ANTHROPIC_API_KEY unless TUTOR=off:
	// TutorEasyModel answers easy and medium questions (default
	// claude-haiku-5-5), TutorHardModel hard ones (default claude-sonnet-5-5).
	// TutorDailyLimit: a student's typed messages a day (50);
	// TutorSchoolLimit: everyone's together a day (6000; 0: no cap);
	// TutorRemixLimit new remixes a student may have made in any
	// TutorRemixDays days (1 in 15; a limit of 0: no cap).
	TutorOff                          bool
	TutorEasyModel, TutorHardModel    string
	TutorDailyLimit, TutorSchoolLimit int
	TutorRemixLimit, TutorRemixDays   int
}

// DefaultPrivacyURL is the privacy policy the stores' listings name.
const DefaultPrivacyURL = "https://sites.google.com/view/makonbook-privacy-policy/"

// DefaultSMSText is the SMS with a code ({code}): the old MakonBook's text
// under the new name. Gateways send only texts they approved, so this one
// must be approved too (SMS_TEXT sends another meanwhile).
const DefaultSMSText = "SATMAKON: Your verification code for SATMAKON is {code}"

// PlayMobileConfig is PlayMobile's account, under the old MakonBook's names
// (PLAYMOBILE_API_URL, _LOGIN, _PASSWORD, _ORIGINATOR,
// _VERIFICATION_TEMPLATE_ID, _VERIFICATION_TEMPLATE_VARIABLE), so its lines
// copy over as they are.
type PlayMobileConfig struct {
	URL, Login, Password, Originator string
	TemplateID, TemplateVariable     string
}

// Load reads configuration through getenv (os.Getenv in production, a map
// lookup in tests) and reports every invalid or missing variable at once.
func Load(getenv func(string) string) (Config, error) {
	var errs []error

	cfg := Config{
		Env:         withDefault(getenv("APP_ENV"), EnvDevelopment),
		HTTPAddr:    withDefault(getenv("HTTP_ADDR"), ":8080"),
		DatabaseURL: getenv("DATABASE_URL"),
	}

	if cfg.Env != EnvDevelopment && cfg.Env != EnvProduction {
		errs = append(errs, fmt.Errorf("APP_ENV must be %q or %q, got %q", EnvDevelopment, EnvProduction, cfg.Env))
	}
	if cfg.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}

	if err := cfg.LogLevel.UnmarshalText([]byte(withDefault(getenv("LOG_LEVEL"), "info"))); err != nil {
		errs = append(errs, fmt.Errorf("LOG_LEVEL: %w", err))
	}

	defaultFormat := "text"
	if cfg.Env == EnvProduction {
		defaultFormat = "json"
	}
	cfg.LogFormat = strings.ToLower(withDefault(getenv("LOG_FORMAT"), defaultFormat))
	if cfg.LogFormat != "text" && cfg.LogFormat != "json" {
		errs = append(errs, fmt.Errorf("LOG_FORMAT must be \"text\" or \"json\", got %q", cfg.LogFormat))
	}

	timeout, err := time.ParseDuration(withDefault(getenv("SHUTDOWN_TIMEOUT"), "15s"))
	if err != nil || timeout <= 0 {
		errs = append(errs, fmt.Errorf("SHUTDOWN_TIMEOUT must be a positive duration such as 15s, got %q", getenv("SHUTDOWN_TIMEOUT")))
	}
	cfg.ShutdownTimeout = timeout

	if cfg.TrustProxy, err = boolVar(getenv, "TRUST_PROXY"); err != nil {
		errs = append(errs, err)
	}

	tz := withDefault(getenv("TIMEZONE"), "Asia/Tashkent")
	if cfg.Location, err = time.LoadLocation(tz); err != nil {
		errs = append(errs, fmt.Errorf("TIMEZONE: unknown time zone %q", tz))
	}

	cfg.HolliHopBaseURL = getenv("HOLLIHOP_BASE_URL")
	cfg.HolliHopAuthKey = getenv("HOLLIHOP_AUTHKEY")

	interval, err := time.ParseDuration(withDefault(getenv("SYNC_INTERVAL"), "15m"))
	if err != nil || interval < time.Minute {
		errs = append(errs, fmt.Errorf("SYNC_INTERVAL must be a duration of at least 1m, got %q", getenv("SYNC_INTERVAL")))
	}
	cfg.SyncInterval = interval

	fullAt, err := time.Parse("15:04", withDefault(getenv("SYNC_FULL_AT"), "03:00"))
	if err != nil {
		errs = append(errs, fmt.Errorf("SYNC_FULL_AT must be a time like 03:00, got %q", getenv("SYNC_FULL_AT")))
	}
	cfg.SyncFullAt = time.Duration(fullAt.Hour())*time.Hour + time.Duration(fullAt.Minute())*time.Minute

	if cfg.HolliHopWriteEnabled, err = boolVar(getenv, "HOLLIHOP_WRITE_ENABLED"); err != nil {
		errs = append(errs, err)
	}
	if cfg.HolliHopAbsentPayable, err = boolVar(getenv, "HOLLIHOP_ABSENT_PAYABLE"); err != nil {
		errs = append(errs, err)
	}
	if cfg.FoundationV2, err = boolVar(getenv, "FOUNDATION_V2"); err != nil {
		errs = append(errs, err)
	}

	cfg.AdminHost = strings.ToLower(strings.TrimSpace(getenv("ADMIN_HOST")))
	if strings.ContainsAny(cfg.AdminHost, "/: ") {
		errs = append(errs, fmt.Errorf("ADMIN_HOST must be a bare host name like admin.makonbook.uz, got %q", cfg.AdminHost))
	}

	cfg.R2Endpoint = strings.TrimSpace(getenv("R2_ENDPOINT_URL"))
	cfg.R2Bucket = strings.TrimSpace(getenv("R2_BUCKET_NAME"))
	cfg.R2Region = withDefault(getenv("R2_REGION"), "auto")
	cfg.R2AccessKeyID = getenv("R2_ACCESS_KEY_ID")
	cfg.R2SecretAccessKey = getenv("R2_SECRET_ACCESS_KEY")
	r2Set := 0
	for _, v := range []string{cfg.R2Endpoint, cfg.R2Bucket, cfg.R2AccessKeyID, cfg.R2SecretAccessKey} {
		if v != "" {
			r2Set++
		}
	}
	if r2Set != 0 && r2Set != 4 {
		errs = append(errs, errors.New("R2_ENDPOINT_URL, R2_BUCKET_NAME, R2_ACCESS_KEY_ID and R2_SECRET_ACCESS_KEY must be set together"))
	}

	cfg.R2UploadsBucket = strings.TrimSpace(getenv("R2_UPLOADS_BUCKET"))
	cfg.R2UploadsAccessKeyID = getenv("R2_UPLOADS_ACCESS_KEY_ID")
	cfg.R2UploadsSecretAccessKey = getenv("R2_UPLOADS_SECRET_ACCESS_KEY")
	cfg.R2UploadsEndpoint = withDefault(strings.TrimSpace(getenv("R2_UPLOADS_ENDPOINT_URL")), cfg.R2Endpoint)
	if up := cfg.R2UploadsBucket + cfg.R2UploadsAccessKeyID + cfg.R2UploadsSecretAccessKey; up != "" &&
		(cfg.R2UploadsBucket == "" || cfg.R2UploadsAccessKeyID == "" || cfg.R2UploadsSecretAccessKey == "" || cfg.R2UploadsEndpoint == "") {
		errs = append(errs, errors.New("R2_UPLOADS_BUCKET, R2_UPLOADS_ACCESS_KEY_ID and R2_UPLOADS_SECRET_ACCESS_KEY must be set together, with R2_UPLOADS_ENDPOINT_URL or R2_ENDPOINT_URL"))
	}

	cfg.FoundationMarkerURL = strings.TrimRight(strings.TrimSpace(getenv("FOUNDATION_MARKER_URL")), "/")
	if cfg.FoundationMarkerURL != "" && !strings.HasPrefix(cfg.FoundationMarkerURL, "http://") && !strings.HasPrefix(cfg.FoundationMarkerURL, "https://") {
		errs = append(errs, errors.New("FOUNDATION_MARKER_URL: want an http:// address, e.g. http://satmakon-marker:8000"))
	}
	cfg.TypesetterURL = strings.TrimRight(strings.TrimSpace(getenv("TYPESETTER_URL")), "/")
	if cfg.TypesetterURL != "" && !strings.HasPrefix(cfg.TypesetterURL, "http://") && !strings.HasPrefix(cfg.TypesetterURL, "https://") {
		errs = append(errs, errors.New("TYPESETTER_URL: want an http:// address, e.g. http://typesetter:8090"))
	}
	cfg.RendererURL = strings.TrimSpace(getenv("RENDERER_URL"))
	if cfg.RendererURL != "" && !strings.HasPrefix(cfg.RendererURL, "ws://") && !strings.HasPrefix(cfg.RendererURL, "http://") {
		errs = append(errs, errors.New("RENDERER_URL: want ws://host:port"))
	}

	cfg.TelegramReviewToken = strings.TrimSpace(getenv("TELEGRAM_REVIEW_TOKEN"))
	if v := strings.TrimSpace(getenv("TELEGRAM_REVIEW_CHAT_ID")); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id == 0 {
			errs = append(errs, errors.New("TELEGRAM_REVIEW_CHAT_ID: want the group's numeric ID, e.g. -1001234567890"))
		}
		cfg.TelegramReviewChatID = id
	}

	cfg.TelegramResultsToken = strings.TrimSpace(getenv("TELEGRAM_RESULTS_TOKEN"))
	if v := strings.TrimSpace(getenv("TELEGRAM_RESULTS_CHAT_ID")); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id == 0 {
			errs = append(errs, errors.New("TELEGRAM_RESULTS_CHAT_ID: want the group's numeric ID, e.g. -1001234567890"))
		}
		cfg.TelegramResultsChatID = id
	}
	for _, v := range strings.Split(getenv("TELEGRAM_RESULTS_SKIP_TOPICS"), ",") {
		if v = strings.TrimSpace(v); v == "" {
			continue
		}
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			errs = append(errs, errors.New("TELEGRAM_RESULTS_SKIP_TOPICS: want topic IDs separated by commas, e.g. 987"))
			break
		}
		cfg.TelegramResultsSkipTopics = append(cfg.TelegramResultsSkipTopics, id)
	}

	cfg.TelegramParentsToken = strings.TrimSpace(getenv("TELEGRAM_PARENTS_TOKEN"))
	onOff := func(name string) bool {
		switch v := strings.ToLower(strings.TrimSpace(getenv(name))); v {
		case "", "off":
		case "on":
			return true
		default:
			errs = append(errs, fmt.Errorf("%s must be on or off, got %q", name, v))
		}
		return false
	}
	cfg.ParentSMS, cfg.ParentSMSAbsence = onOff("PARENT_SMS"), onOff("PARENT_SMS_ABSENCE")
	cfg.ParentSMSLang = withDefault(strings.ToLower(strings.TrimSpace(getenv("PARENT_SMS_LANG"))), "uz")
	if cfg.ParentSMSLang != "uz" && cfg.ParentSMSLang != "ru" && cfg.ParentSMSLang != "both" {
		errs = append(errs, fmt.Errorf("PARENT_SMS_LANG must be uz, ru or both, got %q", cfg.ParentSMSLang))
	}
	cfg.PlayMobileParentTemplate = strings.TrimSpace(getenv("PLAYMOBILE_PARENT_TEMPLATE_ID"))
	cfg.PlayMobileAbsenceTemplate = strings.TrimSpace(getenv("PLAYMOBILE_ABSENCE_TEMPLATE_ID"))

	cfg.TelegramBotToken = getenv("TELEGRAM_BOT_TOKEN")
	cfg.TelegramAlertChatID = getenv("TELEGRAM_ALERT_CHAT_ID")
	if (cfg.TelegramBotToken == "") != (cfg.TelegramAlertChatID == "") {
		errs = append(errs, errors.New("TELEGRAM_BOT_TOKEN and TELEGRAM_ALERT_CHAT_ID must be set together"))
	}

	cfg.AnthropicAPIKey = strings.TrimSpace(getenv("ANTHROPIC_API_KEY"))
	cfg.ModerationModel = strings.TrimSpace(getenv("MODERATION_MODEL"))
	if cfg.ModerationModel != "" && !strings.HasPrefix(cfg.ModerationModel, "claude-") {
		errs = append(errs, errors.New("MODERATION_MODEL: want a Claude model id, e.g. claude-haiku-5-5"))
	}
	cfg.SATNameModel = strings.TrimSpace(getenv("SAT_NAME_MODEL"))
	if cfg.SATNameModel != "" && !strings.HasPrefix(cfg.SATNameModel, "claude-") {
		errs = append(errs, errors.New("SAT_NAME_MODEL: want a Claude model id, e.g. claude-haiku-5-5"))
	}
	cfg.ReportFixModel = strings.TrimSpace(getenv("REPORT_FIX_MODEL"))
	if cfg.ReportFixModel != "" && !strings.HasPrefix(cfg.ReportFixModel, "claude-") {
		errs = append(errs, errors.New("REPORT_FIX_MODEL: want a Claude model id, e.g. claude-opus-5-5"))
	}
	cfg.HomeworkImportModel = withDefault(strings.TrimSpace(getenv("HOMEWORK_IMPORT_MODEL")), strings.TrimSpace(getenv("EXAM_IMPORT_MODEL")))
	if cfg.HomeworkImportModel != "" && !strings.HasPrefix(cfg.HomeworkImportModel, "claude-") {
		errs = append(errs, errors.New("HOMEWORK_IMPORT_MODEL: not a model's name"))
	}
	cfg.ExamImportModel = strings.TrimSpace(getenv("EXAM_IMPORT_MODEL"))
	if cfg.ExamImportModel != "" && !strings.HasPrefix(cfg.ExamImportModel, "claude-") {
		errs = append(errs, errors.New("EXAM_IMPORT_MODEL: want a Claude model id (claude-…)"))
	}
	cfg.ModerationDailyLimit = 20000
	if v := strings.TrimSpace(getenv("MODERATION_DAILY_LIMIT")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			errs = append(errs, errors.New("MODERATION_DAILY_LIMIT: want a whole number of checks a day, 0 for no cap"))
		}
		cfg.ModerationDailyLimit = n
	}

	cfg.TutorOff = strings.EqualFold(strings.TrimSpace(getenv("TUTOR")), "off")
	cfg.TutorEasyModel = strings.TrimSpace(getenv("TUTOR_MODEL_EASY"))
	cfg.TutorHardModel = strings.TrimSpace(getenv("TUTOR_MODEL_HARD"))
	for name, v := range map[string]string{"TUTOR_MODEL_EASY": cfg.TutorEasyModel, "TUTOR_MODEL_HARD": cfg.TutorHardModel} {
		if v != "" && !strings.HasPrefix(v, "claude-") {
			errs = append(errs, fmt.Errorf("%s: want a Claude model id, e.g. claude-haiku-5-5", name))
		}
	}
	cfg.TutorDailyLimit, cfg.TutorSchoolLimit, cfg.TutorRemixLimit, cfg.TutorRemixDays = 50, 6000, 1, 15
	for name, dst := range map[string]*int{
		"TUTOR_DAILY_LIMIT": &cfg.TutorDailyLimit, "TUTOR_SCHOOL_LIMIT": &cfg.TutorSchoolLimit,
		"TUTOR_REMIX_LIMIT": &cfg.TutorRemixLimit, "TUTOR_REMIX_DAYS": &cfg.TutorRemixDays,
	} {
		if v := strings.TrimSpace(getenv(name)); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				errs = append(errs, fmt.Errorf("%s: want a whole number, 0 for no cap", name))
			}
			if name == "TUTOR_REMIX_DAYS" && n < 1 {
				errs = append(errs, errors.New("TUTOR_REMIX_DAYS: want 1 or more (TUTOR_REMIX_LIMIT=0 lifts the cap)"))
			}
			*dst = n
		}
	}

	cfg.DemoPassword = getenv("DEMO_PASSWORD")
	if n := utf8.RuneCountInString(cfg.DemoPassword); n > 0 && (n < 8 || n > 128) {
		errs = append(errs, errors.New("DEMO_PASSWORD must be 8 to 128 characters"))
	}

	errs = append(errs, cfg.loadAccounts(getenv)...)
	errs = append(errs, cfg.loadPush(getenv)...)
	// Only PlayMobile's client says when an SMS surely wasn't sent, which is
	// when it may be tried again (log: development).
	if cfg.ParentSMS && cfg.SMSProvider != "playmobile" && cfg.SMSProvider != "log" {
		errs = append(errs, errors.New("PARENT_SMS=on needs SMS_PROVIDER=playmobile (or log in development)"))
	}
	if cfg.ParentSMSAbsence && cfg.SMSProvider != "playmobile" && cfg.SMSProvider != "log" {
		errs = append(errs, errors.New("PARENT_SMS_ABSENCE=on needs SMS_PROVIDER=playmobile (or log in development)"))
	}

	return cfg, errors.Join(errs...)
}

// loadPlayMobile reads PlayMobile's account for SMS_PROVIDER=playmobile.
func (c *Config) loadPlayMobile(getenv func(string) string) (errs []error) {
	pm := PlayMobileConfig{
		URL:              strings.TrimSpace(getenv("PLAYMOBILE_API_URL")),
		Login:            strings.TrimSpace(getenv("PLAYMOBILE_LOGIN")),
		Password:         getenv("PLAYMOBILE_PASSWORD"),
		Originator:       withDefault(strings.TrimSpace(getenv("PLAYMOBILE_ORIGINATOR")), "SATMAKON"),
		TemplateID:       strings.TrimSpace(getenv("PLAYMOBILE_VERIFICATION_TEMPLATE_ID")),
		TemplateVariable: withDefault(strings.TrimSpace(getenv("PLAYMOBILE_VERIFICATION_TEMPLATE_VARIABLE")), "code"),
	}
	if pm.Login == "" || pm.Password == "" {
		errs = append(errs, errors.New("SMS_PROVIDER=playmobile needs PLAYMOBILE_LOGIN and PLAYMOBILE_PASSWORD"))
	}
	if len(pm.Originator) > 11 {
		errs = append(errs, errors.New("PLAYMOBILE_ORIGINATOR must be 11 characters at most"))
	}
	if u, err := url.Parse(pm.URL); pm.URL != "" && (err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http")) {
		errs = append(errs, errors.New("PLAYMOBILE_API_URL must be an http(s) URL"))
	}
	c.PlayMobile = pm
	return errs
}

// DefaultPushQuietHours keeps the night quiet.
const DefaultPushQuietHours = "22:00-07:00"

var quietHoursShape = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d-([01]\d|2[0-3]):[0-5]\d$`)

func (c *Config) loadPush(getenv func(string) string) (errs []error) {
	c.PushProvider = strings.ToLower(strings.TrimSpace(getenv("PUSH_PROVIDER")))
	c.ExpoAccessToken = strings.TrimSpace(getenv("EXPO_ACCESS_TOKEN"))
	c.PushQuietHours = withDefault(strings.ToLower(strings.TrimSpace(getenv("PUSH_QUIET_HOURS"))), DefaultPushQuietHours)
	switch c.PushProvider {
	case "", "expo":
	case "log":
		if c.Env == EnvProduction {
			errs = append(errs, errors.New("PUSH_PROVIDER=log only writes notifications to the log: not in production"))
		}
	default:
		errs = append(errs, fmt.Errorf("PUSH_PROVIDER must be empty, \"log\" or \"expo\", got %q", c.PushProvider))
	}
	if c.PushQuietHours != "off" && !quietHoursShape.MatchString(c.PushQuietHours) {
		errs = append(errs, fmt.Errorf("PUSH_QUIET_HOURS is like 22:00-07:00, or \"off\", got %q", c.PushQuietHours))
	}
	return errs
}

func (c *Config) loadAccounts(getenv func(string) string) (errs []error) {
	c.SMSProvider = strings.ToLower(strings.TrimSpace(getenv("SMS_PROVIDER")))
	c.EskizEmail = strings.TrimSpace(getenv("ESKIZ_EMAIL"))
	c.EskizPassword = getenv("ESKIZ_PASSWORD")
	c.EskizFrom = withDefault(strings.TrimSpace(getenv("ESKIZ_FROM")), "4546")
	c.SMSText = withDefault(getenv("SMS_TEXT"), DefaultSMSText)
	switch c.SMSProvider {
	case "":
	case "log":
		if c.Env == EnvProduction {
			errs = append(errs, errors.New("SMS_PROVIDER=log only writes codes to the log: not in production"))
		}
	case "eskiz":
		if c.EskizEmail == "" || c.EskizPassword == "" {
			errs = append(errs, errors.New("SMS_PROVIDER=eskiz needs ESKIZ_EMAIL and ESKIZ_PASSWORD"))
		}
	case "playmobile":
		errs = append(errs, c.loadPlayMobile(getenv)...)
	default:
		errs = append(errs, fmt.Errorf("SMS_PROVIDER must be empty, \"log\", \"eskiz\" or \"playmobile\", got %q", c.SMSProvider))
	}
	if !strings.Contains(c.SMSText, "{code}") {
		errs = append(errs, errors.New("SMS_TEXT must contain {code}"))
	}

	c.SMTPHost = strings.TrimSpace(getenv("SMTP_HOST"))
	c.SMTPUsername = strings.TrimSpace(getenv("SMTP_USERNAME"))
	c.SMTPPassword = getenv("SMTP_PASSWORD")
	c.MailFrom = strings.TrimSpace(getenv("MAIL_FROM"))
	port, err := strconv.Atoi(withDefault(strings.TrimSpace(getenv("SMTP_PORT")), "587"))
	if err != nil || port <= 0 || port > 65535 {
		errs = append(errs, fmt.Errorf("SMTP_PORT must be a port number, got %q", getenv("SMTP_PORT")))
	}
	c.SMTPPort = port
	switch {
	case c.SMTPHost == "":
	case strings.EqualFold(c.SMTPHost, "log"):
		c.SMTPHost = "log"
		if c.Env == EnvProduction {
			errs = append(errs, errors.New("SMTP_HOST=log only writes codes to the log: not in production"))
		}
	default:
		if strings.ContainsAny(c.SMTPHost, "/: ") {
			errs = append(errs, fmt.Errorf("SMTP_HOST must be a host name like smtp.gmail.com, got %q", c.SMTPHost))
		}
		if a, err := mail.ParseAddress(c.MailFrom); err != nil || !strings.Contains(a.Address, "@") {
			errs = append(errs, fmt.Errorf("MAIL_FROM must be an address like \"SATMAKON <no-reply@makonbook.uz>\", got %q", c.MailFrom))
		}
	}

	c.TelegramClientID = strings.TrimSpace(getenv("TELEGRAM_CLIENT_ID"))
	c.TelegramClientSecret = strings.TrimSpace(getenv("TELEGRAM_CLIENT_SECRET"))
	if (c.TelegramClientID == "") != (c.TelegramClientSecret == "") {
		errs = append(errs, errors.New("TELEGRAM_CLIENT_ID and TELEGRAM_CLIENT_SECRET must be set together"))
	}

	c.GoogleClientID = strings.TrimSpace(getenv("GOOGLE_CLIENT_ID"))
	c.GoogleClientSecret = strings.TrimSpace(getenv("GOOGLE_CLIENT_SECRET"))
	if (c.GoogleClientID == "") != (c.GoogleClientSecret == "") {
		errs = append(errs, errors.New("GOOGLE_CLIENT_ID and GOOGLE_CLIENT_SECRET must be set together"))
	}
	if origin := strings.TrimSpace(getenv("WEB_ORIGIN")); origin != "" {
		o, err := webOrigin(origin, c.Env)
		if err != nil {
			errs = append(errs, err)
		}
		c.WebOrigin = o
	} else if c.GoogleClientID != "" || c.TelegramClientID != "" {
		errs = append(errs, errors.New("WEB_ORIGIN is required for Google and Telegram sign-in (e.g. https://sat.makonbook.uz)"))
	}
	for id := range strings.SplitSeq(getenv("APPLE_CLIENT_ID"), ",") {
		if id = strings.TrimSpace(id); id != "" {
			c.AppleClientIDs = append(c.AppleClientIDs, id)
		}
	}
	c.AppleTeamID = strings.TrimSpace(getenv("APPLE_TEAM_ID"))
	c.AppleKeyID = strings.TrimSpace(getenv("APPLE_KEY_ID"))
	c.ApplePrivateKey = strings.TrimSpace(getenv("APPLE_PRIVATE_KEY"))
	if key := c.AppleTeamID + c.AppleKeyID + c.ApplePrivateKey; key != "" {
		if c.AppleTeamID == "" || c.AppleKeyID == "" || c.ApplePrivateKey == "" {
			errs = append(errs, errors.New("APPLE_TEAM_ID, APPLE_KEY_ID and APPLE_PRIVATE_KEY must be set together"))
		} else if len(c.AppleClientIDs) == 0 {
			errs = append(errs, errors.New("APPLE_KEY_ID needs APPLE_CLIENT_ID (Sign in with Apple)"))
		}
	}

	c.ContactEmail = strings.TrimSpace(getenv("CONTACT_EMAIL"))
	if a, err := mail.ParseAddress(c.ContactEmail); c.ContactEmail != "" && (err != nil || a.Address != c.ContactEmail) {
		errs = append(errs, fmt.Errorf("CONTACT_EMAIL must be a plain address like help@example.com, got %q", c.ContactEmail))
	}
	c.PrivacyURL = withDefault(strings.TrimSpace(getenv("PRIVACY_URL")), DefaultPrivacyURL)
	if u, err := url.Parse(c.PrivacyURL); err != nil || u.Host == "" || u.Scheme != "https" {
		errs = append(errs, fmt.Errorf("PRIVACY_URL must be an https address, got %q", c.PrivacyURL))
	}
	return errs
}

// webOrigin checks an origin: https://host[:port], or plain http on this
// computer during development. A trailing slash is dropped.
func webOrigin(s, env string) (string, error) {
	bad := fmt.Errorf("WEB_ORIGIN must be an origin like https://sat.makonbook.uz, got %q", s)
	u, err := url.Parse(strings.TrimRight(s, "/"))
	if err != nil || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", bad
	}
	local := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"
	if u.Scheme != "https" && (u.Scheme != "http" || !local || env == EnvProduction) {
		return "", bad
	}
	return u.Scheme + "://" + u.Host, nil
}

// RequireSync reports the settings the HolliHop sync needs but serve doesn't.
func (c Config) RequireSync() error {
	var errs []error
	if c.HolliHopBaseURL == "" {
		errs = append(errs, errors.New("HOLLIHOP_BASE_URL is required"))
	}
	if c.HolliHopAuthKey == "" {
		errs = append(errs, errors.New("HOLLIHOP_AUTHKEY is required"))
	}
	return errors.Join(errs...)
}

func withDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// boolVar reads an optional true/false variable (default false).
func boolVar(getenv func(string) string, name string) (bool, error) {
	switch v := strings.ToLower(strings.TrimSpace(getenv(name))); v {
	case "", "false", "0":
		return false, nil
	case "true", "1":
		return true, nil
	default:
		return false, fmt.Errorf("%s must be true or false, got %q", name, v)
	}
}

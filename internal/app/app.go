// Package app wires features into the HTTP handler.
package app

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/activity"
	"github.com/nazacd/makonbook-api/internal/admin"
	"github.com/nazacd/makonbook-api/internal/arena"
	"github.com/nazacd/makonbook-api/internal/assignments"
	"github.com/nazacd/makonbook-api/internal/attendance"
	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/competitions"
	"github.com/nazacd/makonbook-api/internal/exams"
	"github.com/nazacd/makonbook-api/internal/examtests"
	"github.com/nazacd/makonbook-api/internal/foundation"
	"github.com/nazacd/makonbook-api/internal/gamification"
	"github.com/nazacd/makonbook-api/internal/homework"
	"github.com/nazacd/makonbook-api/internal/lessons"
	"github.com/nazacd/makonbook-api/internal/library"
	"github.com/nazacd/makonbook-api/internal/moderation"
	"github.com/nazacd/makonbook-api/internal/ownhomework"
	"github.com/nazacd/makonbook-api/internal/parentpages"
	"github.com/nazacd/makonbook-api/internal/parents"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/placement"
	"github.com/nazacd/makonbook-api/internal/places"
	"github.com/nazacd/makonbook-api/internal/platform/alert"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/platform/mail"
	"github.com/nazacd/makonbook-api/internal/platform/marker"
	"github.com/nazacd/makonbook-api/internal/platform/r2"
	"github.com/nazacd/makonbook-api/internal/platform/render"
	"github.com/nazacd/makonbook-api/internal/platform/sms"
	"github.com/nazacd/makonbook-api/internal/practice"
	"github.com/nazacd/makonbook-api/internal/push"
	"github.com/nazacd/makonbook-api/internal/rating"
	"github.com/nazacd/makonbook-api/internal/roadmap"
	"github.com/nazacd/makonbook-api/internal/satresults"
	"github.com/nazacd/makonbook-api/internal/school"
	"github.com/nazacd/makonbook-api/internal/staff"
	"github.com/nazacd/makonbook-api/internal/support"
	"github.com/nazacd/makonbook-api/internal/system"
	"github.com/nazacd/makonbook-api/internal/system/systemdb"
	"github.com/nazacd/makonbook-api/internal/tutor"
	"github.com/nazacd/makonbook-api/internal/universities"
	"github.com/nazacd/makonbook-api/internal/vocab"
	adminweb "github.com/nazacd/makonbook-api/web/admin"
)

// Deps are the shared resources features are built from.
type Deps struct {
	// Ctx is the process's: background work started by the handler (the
	// Arena's engine) stops when it ends. nil: context.Background().
	Ctx        context.Context
	Pool       *pgxpool.Pool
	Log        *slog.Logger
	Location   *time.Location // school time zone
	TrustProxy bool           // behind a reverse proxy (X-Forwarded-For)
	// HolliHop checks admins' sign-ins; nil (not configured) refuses them.
	HolliHop admin.HolliHop
	// Results reads HolliHop's students, groups and their history for the
	// teachers' SAT results (spec 37); nil: no results in the admin panel.
	Results satresults.HolliHop
	// ResultNames checks certificates' names less than 95% alike to a
	// student's (spec 37.3); nil: off.
	ResultNames satresults.NameChecker
	// School reads HolliHop for the school's statistics (spec 38); nil: no
	// statistics page.
	School school.HolliHop
	// SecureCookies marks cookies Secure (HTTPS only); off only for local
	// development over plain HTTP.
	SecureCookies bool
	// Push: a sender is configured (PUSH_PROVIDER), so phones may register for
	// push notifications (spec 37). The worker does the sending.
	Push bool
	// HolliHopWriteEnabled: attendance is really written to HolliHop (the
	// worker's setting), so the admin panel can say when it's a dry run.
	HolliHopWriteEnabled bool
	// FoundationV2 serves the Foundation course (spec 41; FOUNDATION_V2).
	FoundationV2 bool
	// FoundationMarker marks the course's typed answers (spec 41.7;
	// FOUNDATION_MARKER_URL); nil or without a URL: no marker.
	FoundationMarker *marker.Client
	// Figures reads question images for the practice editor (SAT MAKON's
	// R2 bucket, read only); nil when not configured.
	Figures *r2.Client
	// Uploads is MakonBook's own R2 bucket, for editors' images; nil when
	// not configured.
	Uploads *r2.Client
	// Renderer draws question pictures (a headless Chrome); nil when not
	// configured.
	Renderer *render.Browser
	// AdminHost serves the admin panel (empty: no panel).
	AdminHost string
	// Notifier tells the admins about parents' reports (Telegram, or the log).
	Notifier alert.Notifier
	// Accounts (spec 21): SMS sends the codes of sign-up and password reset,
	// in SMSText ({code}); nil turns both off. Google turns on Google
	// sign-in; nil leaves it off.
	SMS     sms.Sender
	SMSText string
	Google  *auth.GoogleConfig
	// Mail sends the email codes sign-up can start with; nil: no email.
	Mail mail.Sender
	// Telegram turns on Telegram sign-in (OpenID Connect); nil leaves it off.
	Telegram *auth.TelegramConfig
	// Apple turns on Sign in with Apple (the phone app on iPhones); nil
	// leaves it off.
	Apple *auth.AppleConfig
	// ContactEmail and PrivacyURL are what the app's rules and privacy pages
	// name (spec 45.4); an empty address is left out.
	ContactEmail, PrivacyURL string
	// Moderation checks what students write for others (spec 33); nil: off.
	Moderation *moderation.Service
	// ExamTests is the examiners' test library (spec 40.5); nil: none.
	ExamTests *examtests.Service
	// HomeworkImports: the worker can read the PDFs teachers upload as
	// homework (spec 46: ANTHROPIC_API_KEY).
	HomeworkImports bool
	// HomeworkChannels: what a finished homework check tells parents
	// besides the app (spec 43.4): SMS (PARENT_SMS), Telegram (the parents'
	// bot's token).
	HomeworkChannels homework.Channels
	// TutorBrain is Mako the tutor's models (spec 34); nil: Mako is off.
	TutorBrain tutor.Brain
	// TutorDailyLimit and TutorSchoolLimit: typed messages a day, per
	// student and for everyone (0: the defaults).
	TutorDailyLimit, TutorSchoolLimit int
	// TutorRemixLimit new remixes a student may have made in any
	// TutorRemixDays days; zero keeps the defaults.
	TutorRemixLimit, TutorRemixDays int
}

// Handler builds the complete HTTP handler: every feature's routes behind the
// shared middleware.
func Handler(d Deps) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", httpx.NotFound)

	directory := people.NewDirectory(d.Pool)
	authSvc := auth.NewService(d.Pool, directory, auth.NewHasher()).WithLog(d.Log).WithModeration(d.Moderation)
	if d.SMS != nil {
		authSvc.WithSMS(d.SMS, d.SMSText, d.Log)
	}
	if d.Google != nil {
		authSvc.WithGoogle(*d.Google)
	}
	if d.Mail != nil {
		authSvc.WithMail(d.Mail)
	}
	if d.Telegram != nil {
		authSvc.WithTelegram(*d.Telegram)
	}
	if d.Apple != nil {
		authSvc.WithApple(*d.Apple)
	}
	signIn := system.SignIn{
		Signup: authSvc.SignupEnabled(), Reset: authSvc.ResetEnabled(), Email: authSvc.MailEnabled(), Google: authSvc.GoogleEnabled(),
		Telegram: authSvc.TelegramEnabled(), Apple: authSvc.AppleEnabled(),
	}
	if d.Google != nil {
		signIn.WebOrigin = d.Google.WebOrigin
	} else if d.Telegram != nil {
		signIn.WebOrigin = d.Telegram.WebOrigin
	}
	system.NewHandler(systemdb.New(d.Pool), d.Pool).WithSignIn(signIn).WithPush(d.Push).WithPages(d.ContactEmail, d.PrivacyURL).Register(mux)
	seen := activity.NewRecorder(d.Pool, d.Location) // who used the platform today (spec 31)
	authHandler := auth.NewHandler(authSvc, d.Location, d.TrustProxy).WithActivity(seen.Seen)
	authHandler.Register(mux)
	lessonsSvc := lessons.NewService(d.Pool, d.Location)
	lessonsHandler := lessons.NewHandler(lessonsSvc, d.Location, authHandler.Require)
	lessonsHandler.Register(mux)
	xpSvc := gamification.NewService(d.Pool, d.Location, d.Log)
	gamification.NewHandler(xpSvc, authHandler.RequireContent).Register(mux)
	ratingSvc := rating.NewService(d.Pool)
	ratingHandler := rating.NewHandler(ratingSvc, d.Location, authHandler.Require, authHandler.RequireContent)
	ratingHandler.Register(mux)
	attendanceSvc := attendance.NewService(d.Pool, lessonsSvc).WithXP(xpSvc.Hook())
	attendance.NewHandler(attendanceSvc, d.Location, authHandler.Require).Register(mux)
	notifier := d.Notifier
	if notifier == nil {
		notifier = alert.Log{Logger: d.Log}
	}
	adminURL := ""
	if d.AdminHost != "" {
		adminURL = "https://" + d.AdminHost
	}
	parentsSvc := parents.NewService(d.Pool, directory, attendanceSvc, notifier, adminURL)
	parentsHandler := parents.NewHandler(parentsSvc, d.Location, authHandler.Require, d.TrustProxy, d.Log).WithActivity(seen.Seen).WithRating(ratingHandler.ForParent)
	// From where teachers and the office use the platform: known networks when
	// somebody guesses parent codes (spec 12.2).
	networks := parents.NewNetworks(parentsSvc, d.TrustProxy, d.Log)
	parentsHandler.WithNetworks(networks)
	authHandler.WithTeachersAt(networks.Saw)
	parentsHandler.Register(mux)
	// Push notifications (spec 37): the phones, what each person switched off, a parent's list.
	pushSvc := push.NewService(d.Pool)
	push.NewHandler(pushSvc, authHandler.Require, func(next func(http.ResponseWriter, *http.Request, push.ParentSession)) http.HandlerFunc {
		return parentsHandler.Require(func(w http.ResponseWriter, r *http.Request, s parents.Session) {
			next(w, r, push.ParentSession{ID: s.ID, Student: s.Student, DeviceID: s.DeviceID})
		})
	}).Register(mux)
	var logos universities.Store // the uploads bucket, where the import put the logos
	if d.Uploads != nil {
		logos = d.Uploads
	}
	var books library.Store // the uploads bucket, where the import put the books
	if d.Uploads != nil {
		books = d.Uploads
	}
	library.NewHandler(library.NewService(d.Pool, books).WithXP(xpSvc.Hook(), d.Location), authHandler.RequireContent).Register(mux)
	universitiesSvc := universities.NewService(d.Pool, logos)
	universities.NewHandler(universitiesSvc, authHandler.Require).Register(mux)
	practiceSvc := practiceService(d).WithUniversities(universitiesSvc.SummaryOf).WithXP(xpSvc.Hook())
	// Teachers' own homework (spec 46): their questions are given like the
	// bank's, and kept apart from it.
	var ownFiles ownhomework.Store
	if d.Uploads != nil {
		ownFiles = d.Uploads
	}
	ownSvc := ownhomework.NewService(d.Pool, ownFiles, d.Location, d.Log).WithImports(d.HomeworkImports).WithMarker(d.FoundationMarker)
	practiceSvc.WithOwn(ownhomework.Bank{S: ownSvc})
	// The content is locked for registered students until they add a phone.
	practice.NewHandler(practiceSvc, d.Location, authHandler.RequireContent).Register(mux)
	vocabSvc := vocab.NewService(d.Pool, signer(d.Uploads)).WithXP(xpSvc.Hook(), d.Location).WithModeration(d.Moderation)
	vocab.NewHandler(vocabSvc, d.Location, authHandler.RequireContent).Register(mux)
	// Mako the tutor (spec 34): his guides are made as sets start.
	tutorSvc := tutor.New(d.Pool, practiceSvc, d.TutorBrain, d.Location, d.Log)
	if d.TutorDailyLimit > 0 {
		tutorSvc.DailyLimit = d.TutorDailyLimit
	}
	if d.TutorRemixDays > 0 {
		tutorSvc.RemixLimit, tutorSvc.RemixDays = d.TutorRemixLimit, d.TutorRemixDays
	}
	if d.TutorSchoolLimit > 0 {
		tutorSvc.SchoolLimit = d.TutorSchoolLimit
	}
	tutorHandler := tutor.NewHandler(tutorSvc, authHandler.RequireContent)
	tutorHandler.Register(mux)
	roadmapSvc := roadmap.NewService(d.Pool, practiceSvc, directory).WithXP(xpSvc.Hook()).WithStarted(tutorSvc.Prepare)
	authSvc.WithOnboarded(roadmapSvc.Onboarded)
	roadmap.NewHandler(roadmapSvc, d.Location, authSvc.Profile, authHandler.Require, authHandler.RequireContent).Register(mux)
	var courses *foundation.Handler // the courses (spec 41, 42), while FOUNDATION_V2 is on
	var appHomework homework.AppHomework
	if d.FoundationV2 {
		foundationSvc := foundation.NewService(d.Pool).WithLocation(d.Location).WithMarker(d.FoundationMarker).WithXP(xpSvc.HookAwarded()).
			WithNotifier(notifier, adminURL).WithExplainer(courseMako{tutorSvc}).
			WithLogos(roadmapSvc.LogoURLs, foundation.UniversityLogos(universitiesSvc.List))
		// Each old roadmap gives way to the new course of its subject and
		// level while that course is live (spec 41.5, 42.1).
		roadmapSvc.WithHidden(foundationSvc.Hidden)
		courses = foundation.NewHandler(foundationSvc, authHandler.Require, authHandler.RequireContent)
		courses.Register(mux)
		appHomework = foundationSvc
		ratingSvc.WithApp(foundationSvc) // the weekly ratings' suggestions (spec 29.12)
	}
	assignmentsSvc := assignments.NewService(d.Pool, roadmapSvc, practiceSvc, d.Location)
	assignments.NewHandler(assignmentsSvc, d.Location, authHandler.Require, authHandler.RequireContent).Register(mux)
	ownHandler := ownhomework.NewHandler(ownSvc.WithAssignments(assignmentsSvc), authHandler.Require)
	ownHandler.Register(mux)
	panel := admin.Panel{
		Lessons: lessonsSvc, Attendance: attendanceSvc, People: directory, Practice: practiceSvc, Parents: parentsSvc, SawNetwork: networks.Saw,
		Location: d.Location, WriteEnabled: d.HolliHopWriteEnabled,
		MergeWebAccount: authSvc.MergeWebAccount, ErrNotMergeable: auth.ErrNotMergeable,
	}
	adminHandler := admin.NewHandler(admin.NewService(d.Pool, d.HolliHop), panel, d.TrustProxy, d.SecureCookies)
	adminHandler.Register(mux)
	placement.Register(mux, d.Pool, authHandler.RequireContent, adminHandler.Need(admin.RightAttendance), d.TrustProxy)
	tutorHandler.RegisterAdmin(mux, adminHandler.Need(admin.RightReports)) // Mako's reported answers (spec 45.5)
	ratingHandler.RegisterAdmin(mux, adminHandler.Need(admin.RightRating), adminHandler.Need(admin.RightExams))
	if courses != nil {
		// The flows and delays (spec 42.6); large lesson changes' review apart.
		courses.RegisterAdmin(mux, adminHandler.Need(admin.RightCourses), adminHandler.Need(admin.RightCourseReviews))
	}
	// Mid-term and final exams (spec 35): their results become term grades.
	examsSvc := exams.NewService(d.Pool, d.Location, d.Log)
	examsHandler := exams.NewHandler(examsSvc, authHandler.Require)
	examsHandler.Register(mux)
	examsHandler.RegisterAdmin(mux, adminHandler.Need(admin.RightExams))
	if d.ExamTests != nil {
		examtests.NewHandler(d.ExamTests).Register(mux, adminHandler.Need(admin.RightExams))
	}
	// Support lessons (spec 36): the support teachers admins choose among
	// HolliHop's, or make an account for, branch by branch.
	supportSvc := support.NewService(d.Pool, d.Location, d.Log).WithOwnPassword(authSvc.HasOwnPassword).
		WithPortraits(satresults.NewService(d.Pool, nil))
	authSvc.WithSupport(supportSvc.IsSupportTeacher)
	supportHandler := support.NewHandler(supportSvc, authHandler.Require)
	supportHandler.Register(mux)
	supportHandler.RegisterAdmin(mux, adminHandler.Need(admin.RightSupport), adminHandler.Need(admin.RightSupportLessons),
		adminHandler.Need(admin.RightSupportTopics), adminHandler.Need(admin.RightSupport, admin.RightSupportLessons, admin.RightSupportTopics))
	// The support teacher's homework check and the parent alerts (spec 43).
	homeworkSvc := homework.NewService(d.Pool, d.Location, d.Log).WithNotifier(notifier, adminURL).WithChannels(d.HomeworkChannels)
	if appHomework != nil {
		homeworkSvc.WithApp(appHomework)
	}
	supportSvc.WithPlan(homeworkSvc.Plan)
	// A support teacher's day has the lessons of the teachers they serve too.
	lessonsHandler.WithAttached(func(ctx context.Context, teacher int32, day time.Time) ([]lessons.Attached, error) {
		if ok, err := supportSvc.IsSupportTeacher(ctx, teacher); err != nil || !ok {
			return nil, err
		}
		return homeworkSvc.AttachedLessons(ctx, teacher, day)
	})
	homeworkHandler := homework.NewHandler(homeworkSvc, authHandler.Require, supportSvc.IsSupportTeacher)
	homeworkHandler.Register(mux)
	homeworkHandler.RegisterParent(mux, func(next func(http.ResponseWriter, *http.Request, int32)) http.HandlerFunc {
		return parentsHandler.Require(func(w http.ResponseWriter, r *http.Request, s parents.Session) { next(w, r, s.Student) })
	})
	// The parents' pages in the phone app (spec 12.6), read from what is above.
	parentpages.NewService(d.Pool, parentpages.Sources{Parents: parentsSvc, Homework: homeworkSvc, Rating: ratingSvc, Exams: examsSvc,
		People: directory, Push: pushSvc}).Register(mux, parentsHandler.Require)
	homeworkHandler.RegisterAdmin(mux, adminHandler.Need(admin.RightSupport))
	ownHandler.RegisterAdmin(mux, adminHandler.Need(admin.RightHomework), adminHandler.Need(admin.RightHomeworkCosts))
	seen.RegisterAdmin(mux, adminHandler.Need(admin.RightActivity))
	// Teachers' SAT results (spec 37): the certificates the results bot
	// collects, matched to HolliHop's students and credited to their
	// teachers; the statistics.
	ctx := d.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	// The school's employees (spec 44): the Employees page, and their photos
	// for anyone signed in (the profile shows their own).
	var staffHH staff.HolliHop
	if d.HolliHop != nil {
		staffHH = d.HolliHop
	}
	staffSvc := staff.NewService(d.Pool, staffHH, satresults.NewService(d.Pool, nil))
	staff.NewHandler(staffSvc).RegisterAdmin(mux, adminHandler.Need(admin.RightStaff), adminHandler.Require)
	// Where each office belongs in both statistics (spec 38.5): the Online
	// department, an offline branch in a region, or left out.
	placesSvc := places.NewService(d.Pool)
	places.NewHandler(placesSvc).RegisterAdmin(mux, adminHandler.Need(admin.RightSchool))
	if d.Results != nil {
		results := satresults.NewService(d.Pool, d.Results)
		results.SetNameChecker(d.ResultNames)
		results.Warm(ctx) // HolliHop takes a minute or two: read it before the panel asks
		satresults.NewHandler(results).RegisterAdmin(mux, adminHandler.Need(admin.RightResults), adminHandler.Need(admin.RightResultsSettings))
		placesSvc.AddSource(results.Offices)
	}
	// The school's statistics for its leaders (spec 38): HolliHop's
	// students, groups, teachers and lessons, counted.
	if d.School != nil {
		stats := school.NewService(d.School, d.Location, placesSvc)
		stats.Warm(ctx)
		school.NewHandler(stats).RegisterAdmin(mux, adminHandler.Need(admin.RightSchool))
		placesSvc.AddSource(stats.Offices)
	}
	competitions.NewHandler(roadmapSvc, authHandler.Require, authHandler.RequireContent, adminHandler.Need(admin.RightPractice)).Register(mux)
	// The Arena (spec 32): live duels, played by an engine in this process.
	engine := arena.NewEngine(d.Pool, practiceSvc, d.Location, d.Log).WithXP(xpSvc.Hook()).WithModeration(d.Moderation)
	go engine.Run(ctx)
	arenaHandler := arena.NewHandler(engine, authHandler.RequireContent)
	arenaHandler.Register(mux)
	arenaHandler.RegisterAdmin(mux, adminHandler.Need(admin.RightArena))
	// What those wrote who don't let the AI read it waits for a person (spec 45.2).
	moderation.NewWaitingHandler(d.Pool, d.Log, func(ctx context.Context) string {
		p, _ := admin.PrincipalFrom(ctx)
		return p.Name
	}).
		Decides(authSvc.DecideName, moderation.WaitUsername, moderation.WaitFirstName, moderation.WaitLastName).
		Decides(engine.DecideCupName, moderation.WaitCupName).
		Decides(vocabSvc.DecideDeck, moderation.WaitDeck).
		Register(mux, adminHandler.Need(admin.RightArena))

	var root http.Handler = mux
	if d.AdminHost != "" {
		root = adminHost(d.AdminHost, adminweb.Handler(), mux)
	}
	return httpx.Chain(root,
		httpx.WithRequestContext(d.Log),
		httpx.AccessLog,
		httpx.Recover,
	)
}

// adminHost sends requests for the admin host to the panel, except the
// admin API, which shares its origin (so its cookie stays first-party and
// no CORS is needed). The rest of the API isn't reachable there.
func adminHost(host string, panel, api http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := r.Host
		if name, _, err := net.SplitHostPort(h); err == nil {
			h = name
		}
		if !strings.EqualFold(h, host) {
			api.ServeHTTP(w, r)
			return
		}
		switch p := r.URL.Path; {
		case strings.HasPrefix(p, "/v1/admin/"), p == "/healthz", p == "/readyz":
			api.ServeHTTP(w, r)
		case strings.HasPrefix(p, "/v1/"):
			httpx.NotFound(w, r)
		default:
			panel.ServeHTTP(w, r)
		}
	})
}

// uploadStore keeps a nil client a nil interface (no uploads).
// practiceService is the practice service with what is configured: the
// two image buckets and the picture renderer.
func practiceService(d Deps) *practice.Service {
	svc := practice.NewService(d.Pool, uploadStore(d.Uploads))
	if d.Figures != nil {
		svc.WithBank(d.Figures)
	}
	if d.Renderer != nil {
		page, err := adminweb.CardPage()
		if err != nil {
			d.Log.Warn("no question pictures", "err", err)
		} else {
			svc.WithPictures(d.Renderer, page)
		}
	}
	return svc
}

// signer keeps a nil client a nil interface (no image links).
func signer(c *r2.Client) vocab.Signer {
	if c == nil {
		return nil
	}
	return c
}

func uploadStore(c *r2.Client) practice.Store {
	if c == nil {
		return nil
	}
	return c
}

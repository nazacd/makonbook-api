package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/platform/config"
	"github.com/nazacd/makonbook-api/internal/platform/r2"
	"github.com/nazacd/makonbook-api/internal/platform/render"
	"github.com/nazacd/makonbook-api/internal/practice"
	"github.com/nazacd/makonbook-api/internal/roadmap"
	adminweb "github.com/nazacd/makonbook-api/web/admin"
)

const practiceUsage = `
  practice import [--replace] <path>...
                            load reviewed tests from the makonbook-questionbank checkout:
                            a test folder, its questions.jsonl, or the checkout itself (every
                            test in it). Tests already loaded are skipped; --replace reloads
                            them, as long as no question in them was approved or edited
  practice add <file>       add questions written outside the AI review (a teacher's, or drafts
                            for teachers to check): one JSON object per line with subject, type,
                            stem, choices and correct (or accepted), explanation, domain, skill,
                            difficulty and an optional passage. They wait in review until an
                            editor approves them in the admin panel; repeats are skipped
  practice backfill-answers fill the question bank's answers (question_answers) from level
                            checks, homework and practice sets finished before migration 00045;
                            safe to run again (an answer already there stays)
  practice approve-yellow [--apply] [<test>...]
                            do what the teachers' group does for the yellow questions nobody has
                            touched, in these tests (all when none): apply the fix step's fix and
                            approve. Only fixes safe to take unseen: the same in every review, no
                            person asked for, nothing invented or redrawn, the answer kept, the
                            editor's checks passed. The rest stay in review; red ones are never
                            touched. Without --apply it only lists what it would do
  practice list             tests and how far their review has come
  practice publish          publish every test whose questions are all approved and that changed
                            since its last version (the worker does this every few minutes)
  practice picture <test> <qid> original|fix|question <out.png>
                            draw a question picture (as the Telegram group gets it), e.g.
                            practice picture DAY3 english-m2-04 fix /tmp/q.png; needs
                            RENDERER_URL
`

func validPracticeArgs(args []string) bool {
	switch {
	case len(args) == 2 && (args[1] == "list" || args[1] == "publish" || args[1] == "backfill-answers"):
		return true
	case len(args) == 6 && args[1] == "picture":
		return args[4] == "original" || args[4] == "fix" || args[4] == "question"
	case len(args) == 3 && args[1] == "add":
		return true
	case len(args) >= 2 && args[1] == "approve-yellow":
		return !slices.ContainsFunc(args[2:], func(a string) bool { return strings.HasPrefix(a, "-") && a != "--apply" })
	case len(args) >= 3 && args[1] == "import":
		return args[2] != "--replace" || len(args) >= 4
	}
	return false
}

func runPractice(ctx context.Context, cfg config.Config, args []string, stdout io.Writer) error {
	pool, err := openDB(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	im := practice.Importer{Pool: pool, Uploads: uploadsClient(cfg)} // the figures the fix step drew

	if args[1] == "add" {
		return practiceAdd(ctx, cfg, pool, args[2], stdout)
	}
	if args[1] == "approve-yellow" {
		return practiceApproveYellow(ctx, cfg, im, args[2:], stdout)
	}
	if args[1] == "backfill-answers" {
		n, err := roadmap.NewService(pool, practice.NewService(pool, nil), nil).BackfillAnswers(ctx)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "%d answers added.\n", n)
		return nil
	}
	if args[1] == "picture" {
		return practicePicture(ctx, cfg, pool, args[2], args[3], args[4], args[5], stdout)
	}
	if args[1] == "publish" {
		published, err := publishingService(cfg, pool).Publish(ctx)
		for _, p := range published {
			fmt.Fprintf(stdout, "%-8s published version %d (%d KB with images)\n", p.Code, p.Version, p.Bytes/1024)
		}
		if err == nil && len(published) == 0 {
			fmt.Fprintln(stdout, "Nothing new to publish.")
		}
		return err
	}
	if args[1] == "list" {
		tests, err := practice.NewService(pool, nil).Tests(ctx)
		if err != nil {
			return err
		}
		if len(tests) == 0 {
			fmt.Fprintln(stdout, "No tests loaded yet.")
		}
		for _, t := range tests {
			state := "locked"
			if t.Open {
				state = "OPEN"
			}
			if t.Published > 0 {
				state += fmt.Sprintf(" v%d", t.Published)
			}
			fmt.Fprintf(stdout, "%-8s %-9s approved %3d/%d  to review: red %d, yellow %d  shared with other tests: %d\n",
				t.Code, state, t.Approved, t.Questions, t.Red, t.Yellow, t.Shared)
		}
		return nil
	}

	paths, replace := args[2:], false
	if paths[0] == "--replace" {
		paths, replace = paths[1:], true
	}
	var files []string
	for _, p := range paths {
		found, err := practice.Find(p)
		if err != nil {
			return err
		}
		files = append(files, found...)
	}
	failed := 0
	for _, f := range files {
		t, err := practice.Read(f)
		if err == nil {
			var s practice.Summary
			s, err = im.Import(ctx, t, replace)
			if err == nil && s.Refreshed > 0 {
				fmt.Fprintf(stdout, "%-8s already loaded; %d AI reviews updated (fixes or the bank's text added)\n", s.Code, s.Refreshed)
				continue
			}
			if err == nil {
				verb := "loaded"
				if s.Replaced {
					verb = "reloaded"
				}
				fmt.Fprintf(stdout, "%-8s %s: %d questions (%d new, %d already stored from other tests); green %d, yellow %d, red %d\n",
					s.Code, verb, s.Questions, s.New, s.Repeats, s.Risk["green"], s.Risk["yellow"], s.Risk["red"])
				continue
			}
		}
		if errors.Is(err, practice.ErrImported) {
			fmt.Fprintf(stdout, "%-8s skipped: already loaded\n", t.Code)
			continue
		}
		failed++
		fmt.Fprintf(stdout, "%s: NOT loaded: %v\n", f, err)
	}
	// Green questions get the small fixes their AI review proposed.
	fixed, err := im.ApplyAIFixes(ctx)
	if err != nil {
		return err
	}
	if fixed.Applied+fixed.Review > 0 {
		fmt.Fprintf(stdout, "AI fixes: %d applied to approved questions; %d couldn't be applied, sent to review\n", fixed.Applied, fixed.Review)
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d tests not loaded", failed, len(files))
	}
	return nil
}

// practiceAdd stores a drafts file's questions in review and prints where
// editors find them.
func practiceAdd(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, path string, stdout io.Writer) error {
	f, err := os.Open(path) //nolint:gosec // the operator's own file
	if err != nil {
		return err
	}
	defer f.Close() //nolint:errcheck // read only
	drafts, err := practice.ReadDrafts(f)
	if err != nil {
		return fmt.Errorf("%s: nothing added: %w", path, err)
	}
	added, err := practice.AddDrafts(ctx, pool, drafts)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%d questions added to review", len(added.IDs))
	if len(added.Repeats) > 0 {
		fmt.Fprintf(stdout, "; %d already stored, skipped (lines %v)", len(added.Repeats), added.Repeats)
	}
	fmt.Fprintln(stdout, ".")
	base := "/practice/questions/"
	if cfg.AdminHost != "" {
		base = "https://" + cfg.AdminHost + base
	}
	for _, id := range added.IDs {
		fmt.Fprintln(stdout, "  "+base+id)
	}
	return nil
}

// practiceApproveYellow approves the yellow questions whose fix qualifies, or
// with no --apply lists what it would do, and links the ones left for editors.
func practiceApproveYellow(ctx context.Context, cfg config.Config, im practice.Importer, args []string, stdout io.Writer) error {
	apply := slices.Contains(args, "--apply")
	tests := slices.DeleteFunc(slices.Clone(args), func(a string) bool { return a == "--apply" })
	results, err := im.ApproveYellow(ctx, tests, apply)
	if len(results) == 0 && err == nil {
		fmt.Fprintln(stdout, "No yellow questions waiting for review.")
		return nil
	}
	base := "/practice/questions/"
	if cfg.AdminHost != "" {
		base = "https://" + cfg.AdminHost + base
	}
	approved, left := 0, map[string]int{}
	for _, r := range results {
		if r.Approved() {
			approved++
			fmt.Fprintf(stdout, "%-24s %s\n", r.Place, r.Result)
		}
	}
	for _, r := range results {
		if !r.Approved() {
			why, _, _ := strings.Cut(r.Result, ":") // "… fails the checks: stem" counts as "… fails the checks"
			left[why]++
			fmt.Fprintf(stdout, "%-24s left for an editor: %s  %s%s\n", r.Place, r.Result, base, r.ID)
		}
	}
	verb := "approved"
	if !apply {
		verb = "would be approved (run again with --apply)"
	}
	fmt.Fprintf(stdout, "\n%d yellow questions: %d %s.\n", len(results), approved, verb)
	for _, why := range []string{practice.YellowNoFix, practice.YellowPerson, practice.YellowMadeUp, practice.YellowAnswer,
		practice.YellowDisagree, practice.YellowCantApply} {
		if left[why] > 0 {
			fmt.Fprintf(stdout, "  %d left for an editor: %s\n", left[why], why)
		}
	}
	if apply && approved > 0 {
		fmt.Fprintln(stdout, "Tests now fully approved are published by the worker within 5 minutes (or: practice publish).")
	}
	return err
}

// practicePicture draws one question picture into a file.
func practicePicture(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, test, qid, kind, out string, stdout io.Writer) error {
	svc, err := picturingService(cfg, pool)
	if err != nil {
		return err
	}
	id, err := svc.QuestionID(ctx, test, qid)
	if err != nil {
		return fmt.Errorf("%s %s: %w", test, qid, err)
	}
	png, _, err := svc.Picture(ctx, id, kind, test, nil)
	if err != nil {
		return err
	}
	if err := os.WriteFile(out, png, 0o600); err != nil { //nolint:gosec // the operator names the file
		return err
	}
	fmt.Fprintf(stdout, "wrote %s (%d KB)\n", out, len(png)/1024)
	return nil
}

// picturingService is the practice service that draws question pictures:
// with the renderer, and both image buckets as configured.
func picturingService(cfg config.Config, pool *pgxpool.Pool) (*practice.Service, error) {
	if cfg.RendererURL == "" {
		return nil, errors.New("set RENDERER_URL (the renderer container's DevTools address)")
	}
	page, err := adminweb.CardPage()
	if err != nil {
		return nil, err
	}
	svc := practice.NewService(pool, uploadsClient(cfg)).WithPictures(&render.Browser{URL: cfg.RendererURL}, page)
	if cfg.R2Endpoint != "" {
		svc.WithBank(&r2.Client{Endpoint: cfg.R2Endpoint, Bucket: cfg.R2Bucket, Region: cfg.R2Region,
			AccessKey: cfg.R2AccessKeyID, SecretKey: cfg.R2SecretAccessKey})
	}
	return svc, nil
}

// publishingService is the practice service that publishes tests: it reads
// both image buckets and writes MakonBook's.
func publishingService(cfg config.Config, pool *pgxpool.Pool) *practice.Service {
	svc := practice.NewService(pool, uploadsClient(cfg))
	if cfg.RendererURL != "" { // draws the bank's SVG figures as PNG
		svc.WithPictures(&render.Browser{URL: cfg.RendererURL}, "")
	}
	if cfg.R2Endpoint != "" {
		svc.WithBank(&r2.Client{Endpoint: cfg.R2Endpoint, Bucket: cfg.R2Bucket, Region: cfg.R2Region,
			AccessKey: cfg.R2AccessKeyID, SecretKey: cfg.R2SecretAccessKey})
	}
	return svc
}

// uploadsClient is MakonBook's bucket, or nil (a nil interface) when it isn't set.
func uploadsClient(cfg config.Config) practice.Store {
	if cfg.R2UploadsBucket == "" {
		return nil
	}
	return &r2.Client{Endpoint: cfg.R2UploadsEndpoint, Bucket: cfg.R2UploadsBucket, Region: cfg.R2Region,
		AccessKey: cfg.R2UploadsAccessKeyID, SecretKey: cfg.R2UploadsSecretAccessKey}
}

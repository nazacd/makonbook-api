package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/hollihop"
	"github.com/nazacd/makonbook-api/internal/platform/config"
	"github.com/nazacd/makonbook-api/internal/platform/telegram"
	"github.com/nazacd/makonbook-api/internal/resultsbot"
	"github.com/nazacd/makonbook-api/internal/satresults"
)

const resultsUsage = `
  results import <folder>   load the results group's history (spec 37.6): manifest.json and the
                            files it names, made from the group's export. Every file is checked
                            first; importing the same folder again changes nothing. Needs
                            HOLLIHOP_BASE_URL and HOLLIHOP_AUTHKEY to find the students
  results rematch           match every result again with HolliHop read afresh and the rules
                            as they are now; a person's choices stay
  results portraits <folder>
                            set the teachers' portraits (spec 37.10) from the folder's pictures,
                            each named by its teacher's HolliHop id: 117.jpg or 117-any-name.jpg
                            (JPEG, PNG or WebP, at most 512 KB); others are skipped
  results-bot               collect the score reports sent to the results group
                            (TELEGRAM_RESULTS_TOKEN, TELEGRAM_RESULTS_CHAT_ID,
                            TELEGRAM_RESULTS_SKIP_TOPICS, HOLLIHOP_*)
`

func validResultsArgs(args []string) bool {
	switch {
	case len(args) == 3 && args[1] == "import":
		return true
	case len(args) == 2 && args[1] == "rematch":
		return true
	case len(args) == 3 && args[1] == "portraits":
		return true
	}
	return false
}

// resultsService is the teachers' results with HolliHop to find students.
func resultsService(cfg config.Config, pool *pgxpool.Pool) (*satresults.Service, error) {
	if cfg.HolliHopBaseURL == "" || cfg.HolliHopAuthKey == "" {
		return nil, errors.New("HOLLIHOP_BASE_URL and HOLLIHOP_AUTHKEY are needed to find the students")
	}
	svc := satresults.NewService(pool, hollihop.New(cfg.HolliHopBaseURL, cfg.HolliHopAuthKey))
	if cfg.AnthropicAPIKey != "" {
		svc.SetNameChecker(satresults.NewClaudeNames(cfg.AnthropicAPIKey, cfg.SATNameModel)) // spec 37.3
	}
	return svc, nil
}

func runResults(ctx context.Context, cfg config.Config, args []string, stdout io.Writer) error {
	pool, err := openDB(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	if args[1] == "portraits" { // no students to find
		return loadPortraits(ctx, satresults.NewService(pool, nil), args[2], stdout)
	}
	svc, err := resultsService(cfg, pool)
	if err != nil {
		return err
	}
	switch args[1] {
	case "rematch":
		fmt.Fprintln(stdout, "reading HolliHop afresh (a minute or two)")
		n, err := svc.Rematch(ctx)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "%d results changed\n", n)
		return nil
	}
	fmt.Fprintln(stdout, "checking the files, then reading HolliHop: every student, group and enrollment (a minute or two)")
	sum, err := svc.Import(ctx, args[2], cfg.Location, func(done, total int) {
		if done == 0 {
			fmt.Fprintf(stdout, "HolliHop read; importing %d files\n", total)
			return
		}
		fmt.Fprintf(stdout, "files: %d of %d\n", done, total)
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%d files: %d imported before; %s\n", sum.Files, sum.Before, counts(sum.Posts))
	fmt.Fprintf(stdout, "results: %s\n", counts(sum.Statuses))
	fmt.Fprintf(stdout, "pictures with no name: %d credited to the sender's teacher, %d from accounts with no known teacher (to review)\n",
		sum.BySender, sum.NoTeacher)
	if len(sum.Unreadable) > 0 {
		fmt.Fprintf(stdout, "PDFs that aren't score reports (messages): %v\n", sum.Unreadable)
	}
	return nil
}

// portraitName is a portrait's file: the teacher's HolliHop id, then
// anything.
var portraitName = regexp.MustCompile(`(?i)^([0-9]+)(?:[-_ .][^/]*)?\.(?:jpe?g|png|webp)$`)

func loadPortraits(ctx context.Context, svc *satresults.Service, dir string, stdout io.Writer) error {
	entries, err := os.ReadDir(dir) //nolint:gosec // the operator names the folder
	if err != nil {
		return err
	}
	set := map[int32]int32{} // the file's id: whose portrait it became
	var order []int32
	failed := 0
	for _, e := range entries {
		m := portraitName.FindStringSubmatch(e.Name())
		if e.IsDir() || m == nil {
			fmt.Fprintf(stdout, "skipped %s: not named by a teacher's id\n", e.Name())
			continue
		}
		id, err := strconv.ParseInt(m[1], 10, 32)
		if err != nil || id <= 0 {
			fmt.Fprintf(stdout, "skipped %s: not named by a teacher's id\n", e.Name())
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name())) //nolint:gosec // the operator names the folder
		if err != nil {
			return err
		}
		to, err := svc.SetPortrait(ctx, int32(id), data)
		switch {
		case errors.Is(err, satresults.ErrNotFound):
			fmt.Fprintf(stdout, "FAILED %s: no teacher %d (not in MakonBook, and no results)\n", e.Name(), id)
			failed++
			continue
		case errors.Is(err, satresults.ErrPortraitTooLarge), errors.Is(err, satresults.ErrInvalidPortrait):
			fmt.Fprintf(stdout, "FAILED %s: %v\n", e.Name(), err)
			failed++
			continue
		case err != nil:
			return fmt.Errorf("%s: %w", e.Name(), err)
		}
		set[int32(id)] = to
		order = append(order, int32(id))
	}
	all, err := svc.Portraits(ctx)
	if err != nil {
		return err
	}
	names := map[int32]string{}
	missing := []string{}
	for _, t := range all {
		names[t.ID] = t.Name
		if t.PortraitURL == nil && t.Credited {
			missing = append(missing, t.Name)
		}
	}
	for _, id := range order {
		if to := set[id]; to != id {
			fmt.Fprintf(stdout, "%d: set, for %s (%d merged into it)\n", id, names[to], id)
		} else {
			fmt.Fprintf(stdout, "%d: set, %s\n", id, names[id])
		}
	}
	fmt.Fprintf(stdout, "%d portraits set\n", len(order))
	if len(missing) > 0 {
		fmt.Fprintf(stdout, "with results and no portrait (%d): %s\n", len(missing), strings.Join(missing, ", "))
	}
	if failed > 0 {
		return fmt.Errorf("%d pictures not set", failed)
	}
	return nil
}

func counts(m map[string]int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%d %s", m[k], strings.ReplaceAll(k, "_", " ")))
	}
	return strings.Join(parts, ", ")
}

// resultsBot collects the results group's reports until stopped.
func resultsBot(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	if cfg.TelegramResultsToken == "" { // not set up yet: wait, rather than restart over and over
		log.Warn("TELEGRAM_RESULTS_TOKEN not set: the results bot is off")
		<-ctx.Done()
		return nil
	}
	pool, err := openDB(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	svc, err := resultsService(cfg, pool)
	if err != nil {
		return err
	}
	svc.Warm(ctx) // read HolliHop now, not inside the first certificate's transaction
	bot := resultsbot.New(telegram.New(cfg.TelegramResultsToken), svc, cfg.TelegramResultsChatID, cfg.TelegramResultsSkipTopics, log)
	return bot.Run(ctx)
}

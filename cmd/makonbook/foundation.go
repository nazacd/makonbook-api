package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/nazacd/makonbook-api/internal/foundation"
	"github.com/nazacd/makonbook-api/internal/platform/config"
)

const foundationUsage = `
  foundation import <package.json> [--dry-run] [--min-status final|review|draft] [--allow-dirty]
                            load a course (spec 41, 42: Foundation, Pre-SAT or Advanced, Math or
                            English, by the package's course.subject and course.level) from the
                            course package that the private curriculum repository's
                            tools/export_course.py writes (never committed). Everything is checked
                            first and nothing is stored unless all of it passes; a changed package
                            becomes a new version of its course, live at once. --dry-run only
                            checks. Lessons below --min-status (default final) and a package made
                            from uncommitted changes (--allow-dirty) are refused
  foundation status         every course's imported versions, the live one first
  foundation seed           store every group's lesson flow (spec 42.3), seeding it once from the
                            old count where it should be; the worker does it too. Run it on the
                            deploy that brings the lesson flow; again changes nothing
`

func validFoundationArgs(args []string) bool {
	switch args[1] {
	case "status", "seed":
		return len(args) == 2
	case "import":
		if len(args) < 3 || strings.HasPrefix(args[2], "--") {
			return false
		}
		_, err := foundationFlags(args[3:])
		return err == nil
	}
	return false
}

type foundationOpts struct {
	dryRun bool
	foundation.ImportOptions
}

func foundationFlags(flags []string) (foundationOpts, error) {
	o := foundationOpts{ImportOptions: foundation.ImportOptions{MinStatus: "final"}}
	for i := 0; i < len(flags); i++ {
		switch flags[i] {
		case "--dry-run":
			o.dryRun = true
		case "--allow-dirty":
			o.AllowDirty = true
		case "--min-status":
			if i+1 >= len(flags) || !slices.Contains(foundation.Statuses, flags[i+1]) {
				return o, errors.New("--min-status needs final, review or draft")
			}
			o.MinStatus = flags[i+1]
			i++
		default:
			return o, fmt.Errorf("unknown flag %s", flags[i])
		}
	}
	return o, nil
}

func runFoundation(ctx context.Context, cfg config.Config, args []string, stdout io.Writer) error {
	var pkg *foundation.Package
	var opts foundationOpts
	if args[1] == "import" {
		var err error
		if opts, err = foundationFlags(args[3:]); err != nil {
			return err
		}
		data, err := os.ReadFile(args[2]) //nolint:gosec // the operator's own file
		if err != nil {
			return err
		}
		if pkg, err = foundation.ParsePackage(data); err != nil {
			return err
		}
		if opts.dryRun {
			if problems := pkg.Validate(opts.ImportOptions); len(problems) > 0 {
				return &foundation.InvalidError{Problems: problems}
			}
			def, _ := pkg.Def()
			fmt.Fprintf(stdout, "The package is fine: course %s, %d lessons, %d items, %d figures, commit %s. Nothing stored (--dry-run).\n",
				def.ID, len(pkg.Lessons), len(pkg.Items), len(pkg.Figures), short(pkg.Built.Commit))
			return nil
		}
	}
	pool, err := openDB(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	svc := foundation.NewService(pool).WithLocation(cfg.Location)
	if args[1] == "seed" {
		made, seeded, err := svc.SeedFlows(ctx)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Lesson flows stored: %d groups (%d seeded from the old count).\n", made, seeded)
		return nil
	}
	if args[1] == "import" {
		done, err := svc.Import(ctx, pkg, opts.ImportOptions)
		if err != nil {
			return err
		}
		if done.Changed {
			fmt.Fprintf(stdout, "%s: version %d, live now (%d lessons, %d items, %d figures, commit %s)\n\n",
				done.Course, done.Version, done.Lessons, done.Items, done.Figures, short(pkg.Built.Commit))
		} else {
			fmt.Fprintf(stdout, "%s: unchanged (version %d is this package)\n\n", done.Course, done.Version)
		}
	}
	versions, err := svc.Versions(ctx)
	if err != nil {
		return err
	}
	if len(versions) == 0 {
		fmt.Fprintln(stdout, "No course imported yet.")
		return nil
	}
	for i, v := range versions {
		live := ""
		if i == 0 || versions[i-1].CourseID != v.CourseID {
			live = "  live"
		}
		dirty := ""
		if v.Dirty {
			dirty = " (uncommitted changes)"
		}
		fmt.Fprintf(stdout, "%s  version %d  commit %s%s  imported %s  %d lessons, %d items, %d figures%s\n",
			v.CourseID, v.Version, short(v.GitCommit), dirty, v.ImportedAt.Time.Format("2006-01-02 15:04"), v.Lessons, v.Items, v.Figures, live)
	}
	return nil
}

func short(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}

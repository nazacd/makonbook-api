package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/nazacd/makonbook-api/internal/hollihop"
	"github.com/nazacd/makonbook-api/internal/platform/config"
	"github.com/nazacd/makonbook-api/internal/platform/logging"
	"github.com/nazacd/makonbook-api/internal/satresults"
	"github.com/nazacd/makonbook-api/internal/staff"
	"github.com/nazacd/makonbook-api/internal/support"
)

const staffUsage = `
  staff load <list.xlsx> [<folder>] [--support] [--replace-photos]
                            load the office's staff list into the Employees page (spec 44.3): the
                            first sheet's №, Ism Familiya, Filial, Lavozim, Telefon raqami and Izoh
                            (cleaners are left out). Each is joined to the HolliHop teacher or
                            employee they are (HOLLIHOP_* for its employees). The folder's pictures,
                            named by the list's number (12.jpg or 12-any-name.jpg), become the photos
                            of those who have none; with --replace-photos they replace the photos
                            (and teacher portraits) already there, as studio portraits replace
                            temporary photos. --support makes the academic support staff support
                            teachers of their branches (spec 36); those without a phone are
                            skipped. Loading again updates the same people by their number
`

func validStaffArgs(args []string) bool {
	if len(args) < 3 || args[1] != "load" {
		return false
	}
	files, replace := 0, false
	for _, a := range args[2:] {
		switch {
		case a == "--support":
		case a == "--replace-photos":
			replace = true
		case strings.HasPrefix(a, "-"):
			return false
		default:
			files++
		}
	}
	return files == 2 || files == 1 && !replace // replacing needs the folder
}

func runStaff(ctx context.Context, cfg config.Config, args []string, stdout io.Writer) error {
	var files []string
	withSupport, replacePhotos := false, false
	for _, a := range args[2:] {
		switch a {
		case "--support":
			withSupport = true
		case "--replace-photos":
			replacePhotos = true
		default:
			files = append(files, a)
		}
	}
	f, err := os.Open(files[0]) //nolint:gosec // the operator names the file
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	rows, err := staff.ReadList(f, st.Size())
	if err != nil {
		return fmt.Errorf("%s: %w", files[0], err)
	}
	in := staff.Load{Rows: rows}
	if len(files) == 2 {
		in.Portraits = files[1]
		in.ReplacePhotos = replacePhotos
	}
	pool, err := openDB(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	var hh staff.HolliHop
	if cfg.HolliHopBaseURL != "" && cfg.HolliHopAuthKey != "" {
		client := hollihop.New(cfg.HolliHopBaseURL, cfg.HolliHopAuthKey)
		hh = client
		fmt.Fprintln(stdout, "reading HolliHop's employees")
		if in.Employees, err = client.ListEmployees(ctx); err != nil {
			return fmt.Errorf("HolliHop's employees: %w", err)
		}
	} else {
		fmt.Fprintln(stdout, "HOLLIHOP_BASE_URL and HOLLIHOP_AUTHKEY aren't set: nobody is joined to a HolliHop employee (teachers still are)")
	}
	if withSupport {
		in.Support = support.NewService(pool, cfg.Location, logging.New(io.Discard, slog.LevelError, "text"))
	}
	svc := staff.NewService(pool, hh, satresults.NewService(pool, nil))
	rep, err := svc.Load(ctx, in)
	printStaffReport(stdout, rep)
	return err
}

func printStaffReport(w io.Writer, rep staff.Report) {
	fmt.Fprintf(w, "%d rows: %d added, %d updated, %d cleaners left out", rep.Rows, rep.Added, rep.Updated, rep.Cleaners)
	if rep.Kept > 0 {
		fmt.Fprintf(w, ", %d not changed (another name under the №)", rep.Kept)
	}
	fmt.Fprintln(w)
	for _, s := range []struct {
		title string
		lines []string
	}{
		{"joined", rep.Linked},
		{"to look at on the Employees page", rep.Look},
		{"branch not found", rep.NoBranch},
		{"photos set", rep.Photos},
		{"photos kept", rep.PhotosKept},
		{"pictures not used", rep.PhotoIssue},
		{"support teachers added", rep.Support},
		{"support teachers not added", rep.SupportSkipped},
	} {
		if len(s.lines) == 0 {
			continue
		}
		fmt.Fprintf(w, "\n%s (%d):\n", s.title, len(s.lines))
		for _, l := range s.lines {
			fmt.Fprintln(w, "  "+l)
		}
	}
}

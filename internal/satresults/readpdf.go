package satresults

import (
	"bytes"
	"context"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
	"time"
)

// The library that reads the PDFs goes round for ever on some damaged files
// and asks for all the memory there is on others, and neither can be stopped
// from inside the process. So a report is read in a process of its own: this
// same program, started again as `makonbook read-report`, which may use so
// much memory and is killed when its time is up.

// ReadCommand is the subcommand that reads one report (ReadChild).
const ReadCommand = "read-report"

const (
	// readTime is far more than a report needs (milliseconds).
	readTime = 20 * time.Second
	// readMemory is what reading may take on top of what the program has when
	// it starts (about 70 MB reserved, of which a report uses 30). The results
	// bot's container has 192 MB for both processes.
	readMemory = 80 << 20
	// maxAnswer is the longest answer taken from the child: a report's is
	// under a kilobyte.
	maxAnswer = 1 << 20
)

// started is the child's first byte: it has the file and its limits. If it
// ends before this the file isn't to blame; after it, the file is.
const started = 'r'

// answer is what the child says after started.
type answer struct {
	Report Report
	Err    string // "" or why it isn't a report (ErrNotReport's text)
}

// ReadPDF reads a score report. A PDF that isn't one, has no text (a picture
// of a report saved as PDF), or can't be read within the limits is
// ErrNotReport; any other error isn't the file's doing.
func ReadPDF(ctx context.Context, data []byte) (Report, error) {
	return readPDFWithin(ctx, data, readTime)
}

func readPDFWithin(ctx context.Context, data []byte, limit time.Duration) (Report, error) {
	if len(data) > MaxFileSize {
		return Report{}, fmt.Errorf("%w: the file is too large", ErrNotReport)
	}
	self, err := os.Executable()
	if err != nil {
		return Report{}, fmt.Errorf("satresults: read a PDF: %w", err)
	}
	timed, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	out, stderr := &capped{max: maxAnswer}, &capped{max: 4 << 10, quiet: true}
	cmd := exec.CommandContext(timed, self, ReadCommand) //nolint:gosec // this program itself
	cmd.Env = []string{}                                 // it needs none of the secrets there
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(data), out, stderr
	cmd.WaitDelay = 5 * time.Second
	err = cmd.Run()

	first, _, _ := strings.Cut(stderr.String(), "\n")
	got := out.Bytes()
	switch {
	case ctx.Err() != nil: // the caller is stopping
		return Report{}, ctx.Err()
	case len(got) == 0 || got[0] != started:
		return Report{}, fmt.Errorf("satresults: the PDF reader didn't start: %w (%s)", errors.Join(err, timed.Err()), first)
	case err != nil:
		slog.WarnContext(ctx, "SAT results: a PDF was given up", "bytes", len(data), "out_of_time", timed.Err() != nil, "error", err, "said", first)
		return Report{}, fmt.Errorf("%w: unreadable PDF", ErrNotReport)
	}
	var a answer
	if err := gob.NewDecoder(bytes.NewReader(got[1:])).Decode(&a); err != nil {
		return Report{}, fmt.Errorf("satresults: the PDF reader's answer: %w", err)
	}
	if a.Err != "" {
		return Report{}, fmt.Errorf("%w%s", ErrNotReport, strings.TrimPrefix(a.Err, ErrNotReport.Error()))
	}
	return a.Report, nil
}

// ReadChild is the other end of ReadPDF, run by `makonbook read-report`: a
// PDF comes in, what it says goes out. It limits the whole process, so it is
// for a process that does nothing else.
func ReadChild(in io.Reader, out io.Writer) error { return readChild(in, out, readMemory) }

func readChild(in io.Reader, out io.Writer, memory int64) error {
	data, err := io.ReadAll(io.LimitReader(in, MaxFileSize))
	if err != nil {
		return err
	}
	// The parent stops it on time; the processor's time is for when the parent
	// is gone. It adds up over the cores, so it is longer.
	if err := limitSelf(uint64(memory), 4*readTime); err != nil { //nolint:gosec // never negative
		return fmt.Errorf("set the limits: %w", err)
	}
	debug.SetMemoryLimit(memory) // collect garbage sooner rather than run into the limit
	if _, err := out.Write([]byte{started}); err != nil {
		return err
	}
	var a answer
	if a.Report, err = readPDF(data); err != nil {
		a.Err = err.Error()
	}
	return gob.NewEncoder(out).Encode(a)
}

// capped keeps up to max bytes. More is an error, or dropped if quiet.
type capped struct {
	bytes.Buffer
	max   int
	quiet bool
}

func (c *capped) Write(p []byte) (int, error) {
	room := c.max - c.Len()
	if len(p) <= room {
		return c.Buffer.Write(p)
	}
	if !c.quiet {
		return 0, errors.New("too long an answer")
	}
	c.Buffer.Write(p[:room])
	return len(p), nil
}

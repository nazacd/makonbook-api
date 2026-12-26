package examtests

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/examtests/examtestsdb"
)

// The background work, run by the worker: imports and builds in two lanes
// (a build doesn't wait behind a long import), each job beating while it
// runs, so one a restart cut off is picked up again from where it stopped.

const (
	maxAttempts = 4                // claims of one job before it fails
	beatEvery   = 30 * time.Second // the heartbeat; a job silent for 3 minutes is taken again
	quietFor    = 20               // seconds after the last edit before the PDFs are remade
)

// Loop runs the library's jobs until ctx ends.
func (s *Service) Loop(ctx context.Context) {
	go s.lane(ctx, "import")
	s.lane(ctx, "build")
}

func (s *Service) lane(ctx context.Context, kind string) {
	for ctx.Err() == nil {
		ran, err := s.RunNext(ctx, kind)
		if err != nil && ctx.Err() == nil {
			s.log.Error("exam tests: job", "kind", kind, "err", err)
		}
		if ran {
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}
}

// RunNext runs the next job of a kind (import or build); false when there
// was none. Before a build, it queues the tests whose PDFs are stale.
func (s *Service) RunNext(ctx context.Context, kind string) (bool, error) {
	q := examtestsdb.New(s.pool)
	switch kind {
	case "import":
		if !s.CanImport() {
			return false, nil
		}
	case "build":
		if !s.canBuild() {
			return false, nil
		}
		ids, err := q.StaleTests(ctx, quietFor)
		if err != nil {
			return false, err
		}
		for _, id := range ids {
			if _, err := q.InsertJob(ctx, examtestsdb.InsertJobParams{TestID: id, Kind: "build", CreatedBy: "worker", Data: []byte("{}")}); err != nil {
				s.log.Warn("exam tests: queue a build", "err", err) // another worker queued it
			}
		}
	}
	job, err := q.ClaimJob(ctx, kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if job.Attempts > maxAttempts {
		return true, s.fail(ctx, job, errors.New("it stopped several times: try again"))
	}
	jctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		t := time.NewTicker(beatEvery)
		defer t.Stop()
		for {
			select {
			case <-jctx.Done():
				return
			case <-t.C:
				_ = q.BeatJob(jctx, job.ID)
			}
		}
	}()
	switch job.Kind {
	case "import":
		err = s.runImport(jctx, job)
	default:
		err = s.build(jctx, job)
	}
	if ctx.Err() != nil {
		return true, nil // shutting down: the job is taken again after the restart
	}
	if err != nil {
		return true, s.fail(ctx, job, err)
	}
	return true, q.FinishJob(ctx, examtestsdb.FinishJobParams{ID: job.ID})
}

// fail ends a job with what went wrong: a failed import can be tried again;
// a failed build shows its error on the test.
func (s *Service) fail(ctx context.Context, job examtestsdb.ExamTestJob, cause error) error {
	s.log.Warn("exam tests: job failed", "job", job.ID, "kind", job.Kind, "err", cause)
	msg := clip(cause.Error(), 400)
	var ie *ImportError
	if errors.As(cause, &ie) {
		msg = ie.Message
	}
	q := examtestsdb.New(s.pool)
	if err := q.FinishJob(ctx, examtestsdb.FinishJobParams{ID: job.ID, Error: textArg(&msg)}); err != nil {
		return err
	}
	if job.Kind == "import" {
		return q.SetState(ctx, examtestsdb.SetStateParams{ID: job.TestID, State: StateFailed})
	}
	t, err := q.GetTest(ctx, job.TestID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return q.SetBuildError(ctx, examtestsdb.SetBuildErrorParams{ID: t.ID, BuildError: textArg(&msg), Revision: t.Revision})
}

// What an import failed on (ImportError.Code).
const (
	ImportNoTest  = "no_test"  // no questions in the PDF
	ImportTooMany = "too_many" // more than one test's
	ImportUnread  = "unread"   // too much of it couldn't be read
	ImportNoFile  = "no_file"  // the PDF is gone from the bucket
)

// ImportError is a failure the examiner reads as it is; Code says which.
type ImportError struct{ Code, Message string }

func (e *ImportError) Error() string { return e.Message }

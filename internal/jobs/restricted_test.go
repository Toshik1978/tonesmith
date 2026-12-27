package jobs_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/jobs"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// soon is a schedule that is due a moment after the time it is asked at.
type soon struct{}

func (soon) Next(t time.Time) time.Time { return t.Add(200 * time.Millisecond) }

// The service may run as a role that only reads and writes data. River rebuilds its indexes once a day unless told
// not to, which such a role may not do, so the schedule is hastened here to see that nothing is attempted.
func TestTheRunnerAttemptsNothingThatNeedsToOwnTheTables(t *testing.T) {
	t.Parallel()

	databaseURL := testutil.MigratedDatabase(t)

	pool, err := store.Open(t.Context(), testutil.RestrictedRole(t, databaseURL), 5)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	t.Cleanup(pool.Close)

	worker := &echoWorker{
		logger: testutil.NewLogCapture(t, observability.WithCorrelation), seen: make(chan string, 1),
	}
	registry := jobs.NewRegistry()

	if err = jobs.AddWorker(registry, worker); err != nil {
		t.Fatal(err)
	}

	// Periodic jobs are enqueued by the leader only, which also rebuilds the indexes: once this one has run, the
	// client is the leader.
	registry.AddPeriodic(river.NewPeriodicJob(
		river.PeriodicInterval(time.Hour),
		func() (river.JobArgs, *river.InsertOpts) { return echoArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true},
	))

	capture := testutil.NewLogCapture(t, observability.WithCorrelation)
	config := jobs.RiverConfig(jobs.Config{
		Pool: pool, Logger: capture.Logger(), Random: clock.NewFakeRandom(), Registry: registry,
	})
	config.ReindexerSchedule = soon{}

	client, err := river.NewClient(riverpgxv5.New(pool), config)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	before := indexFiles(t, pool)

	if err = client.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}

	select {
	case <-worker.seen:
	case <-time.After(waitTimeout):
		t.Fatalf("the periodic job never ran\nlogs: %s", capture.String())
	}

	// Long enough for the staggered start of the maintenance and several of its runs.
	time.Sleep(3 * time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), waitTimeout)
	defer cancel()

	if err = client.Stop(ctx); err != nil {
		t.Errorf("Stop: %v", err)
	}

	for _, entry := range capture.Entries() {
		t.Errorf("logged under the restricted role: %v", entry)
	}

	if after := indexFiles(t, pool); after != before {
		t.Errorf("indexes of the jobs were rebuilt: files %s, then %s", before, after)
	}
}

// indexFiles names the files of the indexes of the job table; rebuilding an index gives it a new one.
func indexFiles(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()

	rows, err := pool.Query(t.Context(), `SELECT indexrelid::regclass::text || ':' || pg_relation_filenode(indexrelid)
		FROM pg_index WHERE indrelid = 'river_job'::regclass ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}

	files, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}

	return strings.Join(files, " ")
}

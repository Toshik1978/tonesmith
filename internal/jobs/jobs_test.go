package jobs_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/pprof"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/jobs"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

const waitTimeout = 15 * time.Second

// The ID that observability.NewCorrelationID derives from clock.NewFakeRandom: the bytes 0 to 15 in hex.
const fakeRandomID = "000102030405060708090a0b0c0d0e0f"

// echoArgs is a job whose worker reports the correlation ID it sees in its context.
type echoArgs struct{}

func (echoArgs) Kind() string { return "test_echo" }

type echoWorker struct {
	river.WorkerDefaults[echoArgs]

	logger *testutil.LogCapture
	seen   chan string
}

func (w *echoWorker) Work(ctx context.Context, _ *river.Job[echoArgs]) error {
	w.logger.Logger().InfoContext(ctx, "echo job ran")

	w.seen <- observability.CorrelationID(ctx)

	return nil
}

// blockArgs is a job that runs until it is released or its context is cancelled.
type blockArgs struct{}

func (blockArgs) Kind() string { return "test_block" }

type blockWorker struct {
	river.WorkerDefaults[blockArgs]

	started chan struct{}
	release chan struct{}
	// outcome receives nil when the job was released and the context error when it was cancelled.
	outcome chan error
}

func (w *blockWorker) Work(ctx context.Context, _ *river.Job[blockArgs]) error {
	w.started <- struct{}{}

	select {
	case <-w.release:
		w.outcome <- nil

		return nil
	case <-ctx.Done():
		err := fmt.Errorf("job context done: %w", ctx.Err())
		w.outcome <- err

		return err
	}
}

// failArgs is a job whose worker fails, by returning an error or by panicking.
type failArgs struct {
	Panic bool   `json:"panic"`
	Note  string `json:"note"`
}

func (failArgs) Kind() string { return "test_fail" }

type failWorker struct {
	river.WorkerDefaults[failArgs]
}

func (*failWorker) Work(_ context.Context, job *river.Job[failArgs]) error {
	if job.Args.Panic {
		panic("worker exploded")
	}

	return errors.New("worker failed")
}

// stubbornArgs is a job whose worker ignores the cancellation of its context and returns only when released.
type stubbornArgs struct{}

func (stubbornArgs) Kind() string { return "test_stubborn" }

type stubbornWorker struct {
	river.WorkerDefaults[stubbornArgs]

	started chan struct{}
	release chan struct{}
}

func (w *stubbornWorker) Work(context.Context, *river.Job[stubbornArgs]) error {
	w.started <- struct{}{}

	<-w.release

	return nil
}

type fixture struct {
	pool    *pgxpool.Pool
	capture *testutil.LogCapture
	client  *jobs.Client
}

// newFixture builds a client on a migrated database with the registry filled by register. The client is not
// started; stopping it at the end of the test is the fixture's job once it has been started.
func newFixture(t *testing.T, register func(*jobs.Registry, *testutil.LogCapture)) *fixture {
	t.Helper()

	capture := testutil.NewLogCapture(t, observability.WithCorrelation)
	registry := jobs.NewRegistry()
	register(registry, capture)

	pool := testutil.MigratedPool(t)

	cfg := jobs.Config{
		Pool:     pool,
		Logger:   capture.Logger(),
		Random:   clock.NewFakeRandom(),
		Registry: registry,
	}

	client, err := jobs.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	return &fixture{pool: pool, capture: capture, client: client}
}

func (f *fixture) start(t *testing.T) {
	t.Helper()

	if err := f.client.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), waitTimeout)
		defer cancel()

		// The error is deliberately ignored: tests that stop the client themselves make this a second, harmless stop.
		_ = f.client.Stop(ctx)
	})
}

//nolint:ireturn // A generic test helper: the same wait serves channels of strings, errors and signals.
func receive[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()

	select {
	case v := <-ch:
		return v
	case <-time.After(waitTimeout):
		t.Fatalf("timed out waiting for %s", what)

		panic("unreachable")
	}
}

func registerEcho(seen chan string) func(*jobs.Registry, *testutil.LogCapture) {
	return func(r *jobs.Registry, capture *testutil.LogCapture) {
		if err := jobs.AddWorker(r, &echoWorker{logger: capture, seen: seen}); err != nil {
			panic(err)
		}
	}
}

func TestJobSeesTheCorrelationIDItWasEnqueuedWith(t *testing.T) {
	t.Parallel()

	seen := make(chan string, 1)
	f := newFixture(t, registerEcho(seen))
	f.start(t)

	ctx := observability.WithCorrelationID(context.Background(), "req-42")

	if _, err := f.client.Insert(ctx, echoArgs{}, nil); err != nil {
		t.Fatalf("Insert: %v", err)
	}

	if got := receive(t, seen, "the job to run"); got != "req-42" {
		t.Fatalf("correlation ID in the worker context = %q, want req-42", got)
	}

	var logged bool

	for _, entry := range f.capture.Entries() {
		if entry["msg"] == "echo job ran" {
			logged = true

			if entry["correlation_id"] != "req-42" {
				t.Errorf("worker log entry correlation_id = %v, want req-42", entry["correlation_id"])
			}
		}
	}

	if !logged {
		t.Errorf("the worker's log entry was not captured: %s", f.capture.String())
	}
}

func TestEnqueueStoresTheCorrelationIDInJobMetadata(t *testing.T) {
	t.Parallel()

	f := newFixture(t, registerEcho(make(chan string, 1)))

	ctx := observability.WithCorrelationID(context.Background(), "req-77")
	opts := &river.InsertOpts{Metadata: []byte(`{"origin":"test"}`)}

	// The client is not started, so the job stays queued and its stored row can be read back.
	result, err := f.client.Insert(ctx, echoArgs{}, opts)
	if err != nil {
		t.Fatalf("Insert: %v", err)
	}

	var metadata map[string]string
	if err = json.Unmarshal(result.Job.Metadata, &metadata); err != nil {
		t.Fatalf("metadata %s is not a JSON object of strings: %v", result.Job.Metadata, err)
	}

	if metadata["correlation_id"] != "req-77" || metadata["origin"] != "test" {
		t.Errorf("metadata = %v, want correlation_id req-77 with the caller's own keys kept", metadata)
	}
}

func TestEnqueueWithoutACorrelationIDGeneratesOne(t *testing.T) {
	t.Parallel()

	seen := make(chan string, 1)
	f := newFixture(t, registerEcho(seen))
	f.start(t)

	result, err := f.client.Insert(context.Background(), echoArgs{}, nil)
	if err != nil {
		t.Fatalf("Insert: %v", err)
	}

	if !strings.Contains(string(result.Job.Metadata), fakeRandomID) {
		t.Errorf("stored metadata = %s, want it to hold the generated ID %s", result.Job.Metadata, fakeRandomID)
	}

	if got := receive(t, seen, "the job to run"); got != fakeRandomID {
		t.Fatalf("correlation ID in the worker context = %q, want the generated %q", got, fakeRandomID)
	}
}

func TestPeriodicJobCarriesACorrelationID(t *testing.T) {
	t.Parallel()

	seen := make(chan string, 4)
	f := newFixture(t, func(r *jobs.Registry, capture *testutil.LogCapture) {
		registerEcho(seen)(r, capture)

		r.AddPeriodic(river.NewPeriodicJob(
			river.PeriodicInterval(time.Hour),
			func() (river.JobArgs, *river.InsertOpts) { return echoArgs{}, nil },
			&river.PeriodicJobOpts{RunOnStart: true},
		))
	})
	f.start(t)

	if got := receive(t, seen, "the periodic job to run"); got != fakeRandomID {
		t.Fatalf("correlation ID of the periodic job = %q, want the generated %q", got, fakeRandomID)
	}
}

func TestJobsRunAfterTheStartContextEnds(t *testing.T) {
	t.Parallel()

	seen := make(chan string, 1)
	f := newFixture(t, registerEcho(seen))

	ctx, cancel := context.WithCancel(context.Background())
	if err := f.client.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	cancel()
	t.Cleanup(func() { _ = f.client.Stop(context.Background()) })

	if _, err := f.client.Insert(context.Background(), echoArgs{}, nil); err != nil {
		t.Fatalf("Insert: %v", err)
	}

	receive(t, seen, "the job to run")
}

func TestEndingTheStartContextLeavesRunningJobsToStop(t *testing.T) {
	t.Parallel()

	blocker := newBlocker()
	f := newFixture(t, registerBlocker(blocker))

	startCtx, cancelStart := context.WithCancel(context.Background())
	if err := f.client.Start(startCtx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	t.Cleanup(func() { _ = f.client.Stop(context.Background()) })

	if _, err := f.client.Insert(context.Background(), blockArgs{}, nil); err != nil {
		t.Fatalf("Insert: %v", err)
	}

	receive(t, blocker.started, "the job to start")
	cancelStart()

	select {
	case err := <-blocker.outcome:
		t.Fatalf("the job ended (%v) with the start context", err)
	case <-time.After(300 * time.Millisecond):
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	if err := f.client.Stop(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Stop = %v, want an error wrapping context.DeadlineExceeded", err)
	}

	if got := receive(t, blocker.outcome, "the job outcome"); !errors.Is(got, context.Canceled) {
		t.Errorf("the job ended with %v, want Stop to cancel it", got)
	}
}

// goroutinesLabelled counts the goroutines that carry the profiler label, which every goroutine inherits from the
// one that started it.
func goroutinesLabelled(t *testing.T, label string) int {
	t.Helper()

	var profile strings.Builder
	if err := pprof.Lookup("goroutine").WriteTo(&profile, 1); err != nil {
		t.Fatalf("reading the goroutine profile: %v", err)
	}

	return strings.Count(profile.String(), label)
}

// A database that does not answer, here a pool with no free connection, must not hold up a shutdown.
func TestStartEndsWithItsContextWhileWaitingForTheDatabase(t *testing.T) {
	t.Parallel()

	f := newFixture(t, registerEcho(make(chan string, 1)))

	held := make([]*pgxpool.Conn, 0, f.pool.Config().MaxConns)

	release := func() {
		for _, conn := range held {
			conn.Release()
		}

		held = nil
	}
	t.Cleanup(release)

	for range f.pool.Config().MaxConns {
		conn, err := f.pool.Acquire(context.Background())
		if err != nil {
			t.Fatalf("Acquire: %v", err)
		}

		held = append(held, conn)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	const label = "start-with-a-full-pool"

	started := make(chan error, 1)

	go pprof.Do(ctx, pprof.Labels("test", label), func(ctx context.Context) { started <- f.client.Start(ctx) })

	if err := receive(t, started, "Start to give up"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Start = %v, want an error wrapping context.DeadlineExceeded", err)
	}

	// The goroutines that are about to return may still be listed for a moment.
	deadline := time.Now().Add(waitTimeout)
	for goroutinesLabelled(t, label) > 0 {
		if time.Now().After(deadline) {
			t.Fatal("goroutines of the failed Start are still running")
		}

		time.Sleep(20 * time.Millisecond)
	}

	release()
	f.start(t)
}

func TestStartWithACancelledContextFails(t *testing.T) {
	t.Parallel()

	f := newFixture(t, registerEcho(make(chan string, 1)))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := f.client.Start(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Start = %v, want an error wrapping context.Canceled", err)
	}
}

func TestStartFailsWithoutAWorker(t *testing.T) {
	t.Parallel()

	f := newFixture(t, func(*jobs.Registry, *testutil.LogCapture) {})

	if err := f.client.Start(context.Background()); err == nil {
		t.Error("Start of a client without a worker succeeded, want an error")
	}
}

// The schema is a copy of River's migration steps, so the module and the copy must be upgraded together. A new
// step fails the validation below, and a changed one the comparison of the texts.
func TestTheVendoredSchemaIsThatOfTheRiverModule(t *testing.T) {
	t.Parallel()

	files, err := filepath.Glob("../store/migrations/*_river*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("finding the migrations of the job queue: %v %v", files, err)
	}

	var vendored strings.Builder

	for _, file := range files {
		content, readErr := os.ReadFile(file)
		if readErr != nil {
			t.Fatalf("reading %s: %v", file, readErr)
		}

		vendored.Write(content)
	}

	migrator, err := rivermigrate.New(riverpgxv5.New(nil), nil)
	if err != nil {
		t.Fatalf("rivermigrate.New: %v", err)
	}

	for _, step := range migrator.AllVersions() {
		for direction, sql := range map[string]string{"up": step.SQLUp, "down": step.SQLDown} {
			// The copy is what "river migrate-get" prints, which names no schema.
			sql = strings.TrimSpace(strings.ReplaceAll(sql, "/* TEMPLATE: schema */", ""))
			if !strings.Contains(vendored.String(), sql) {
				t.Errorf("step %d (%s) of the River module is not in the vendored schema", step.Version, direction)
			}
		}
	}
}

func TestRiverFindsItsSchemaAppliedByGoose(t *testing.T) {
	t.Parallel()

	f := newFixture(t, registerEcho(make(chan string, 1)))

	migrator, err := rivermigrate.New(riverpgxv5.New(f.pool), nil)
	if err != nil {
		t.Fatalf("rivermigrate.New: %v", err)
	}

	result, err := migrator.Validate(context.Background(), nil)
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}

	if !result.OK {
		t.Errorf("River's migration table does not list every migration as applied: %v", result.Messages)
	}
}

func newBlocker() *blockWorker {
	return &blockWorker{
		started: make(chan struct{}, 1),
		release: make(chan struct{}),
		outcome: make(chan error, 1),
	}
}

func registerBlocker(w *blockWorker) func(*jobs.Registry, *testutil.LogCapture) {
	return func(r *jobs.Registry, _ *testutil.LogCapture) {
		if err := jobs.AddWorker(r, w); err != nil {
			panic(err)
		}
	}
}

func TestStopWaitsForRunningJobs(t *testing.T) {
	t.Parallel()

	blocker := newBlocker()
	f := newFixture(t, registerBlocker(blocker))
	f.start(t)

	if _, err := f.client.Insert(context.Background(), blockArgs{}, nil); err != nil {
		t.Fatalf("Insert: %v", err)
	}

	receive(t, blocker.started, "the job to start")

	ctx, cancel := context.WithTimeout(context.Background(), waitTimeout)
	defer cancel()

	stopped := make(chan error, 1)

	go func() { stopped <- f.client.Stop(ctx) }()

	select {
	case err := <-stopped:
		t.Fatalf("Stop returned (%v) while a job was still running", err)
	case <-time.After(300 * time.Millisecond):
	}

	close(blocker.release)

	if err := receive(t, stopped, "Stop to return"); err != nil {
		t.Errorf("Stop after the job finished = %v, want nil", err)
	}

	if err := receive(t, blocker.outcome, "the job outcome"); err != nil {
		t.Errorf("the job was cancelled (%v), want it to finish", err)
	}
}

func TestStopCancelsJobsThatOutlastTheDeadline(t *testing.T) {
	t.Parallel()

	blocker := newBlocker()
	f := newFixture(t, registerBlocker(blocker))
	f.start(t)

	if _, err := f.client.Insert(context.Background(), blockArgs{}, nil); err != nil {
		t.Fatalf("Insert: %v", err)
	}

	receive(t, blocker.started, "the job to start")

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	err := f.client.Stop(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Stop = %v, want an error wrapping context.DeadlineExceeded", err)
	}

	if got := receive(t, blocker.outcome, "the job outcome"); !errors.Is(got, context.Canceled) {
		t.Errorf("the job ended with %v, want its context cancelled", got)
	}
}

// The deadline of the context is the whole budget of a stop: cancelling the jobs and waiting for them fits in it.
func TestStopReturnsByItsDeadlineForJobsThatIgnoreCancellation(t *testing.T) {
	t.Parallel()

	const budget = 2 * time.Second

	worker := &stubbornWorker{started: make(chan struct{}, 1), release: make(chan struct{})}
	f := newFixture(t, func(r *jobs.Registry, _ *testutil.LogCapture) {
		if err := jobs.AddWorker(r, worker); err != nil {
			panic(err)
		}
	})
	f.start(t)
	// Registered after start, so it runs before the fixture's final Stop: the job must end for that Stop to finish.
	t.Cleanup(func() { close(worker.release) })

	if _, err := f.client.Insert(context.Background(), stubbornArgs{}, nil); err != nil {
		t.Fatalf("Insert: %v", err)
	}

	receive(t, worker.started, "the job to start")

	begin := time.Now()

	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()

	err := f.client.Stop(ctx)
	elapsed := time.Since(begin)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Stop = %v, want an error wrapping context.DeadlineExceeded", err)
	}

	// Generous for a slow machine, and well below the five seconds that a job may get to return.
	if elapsed > budget+time.Second {
		t.Errorf("Stop took %v, want it within its budget of %v", elapsed, budget)
	}
}

func TestStopCancelsJobsEarlyEnoughForThemToReturn(t *testing.T) {
	t.Parallel()

	const budget = 4 * time.Second

	blocker := newBlocker()
	f := newFixture(t, registerBlocker(blocker))
	f.start(t)

	if _, err := f.client.Insert(context.Background(), blockArgs{}, nil); err != nil {
		t.Fatalf("Insert: %v", err)
	}

	receive(t, blocker.started, "the job to start")

	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()

	err := f.client.Stop(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Stop = %v, want an error wrapping context.DeadlineExceeded", err)
	}

	// The job returned and Stop did too while the budget still ran.
	if ctx.Err() != nil {
		t.Error("Stop used up its whole budget although the job returned when cancelled")
	}

	select {
	case got := <-blocker.outcome:
		if !errors.Is(got, context.Canceled) {
			t.Errorf("the job ended with %v, want its context cancelled", got)
		}
	default:
		t.Error("Stop returned before the cancelled job did")
	}
}

func TestAddWorkerRejectsADuplicateKind(t *testing.T) {
	t.Parallel()

	registry := jobs.NewRegistry()

	if err := jobs.AddWorker(registry, newBlocker()); err != nil {
		t.Fatalf("first AddWorker: %v", err)
	}

	if err := jobs.AddWorker(registry, newBlocker()); err == nil {
		t.Error("second AddWorker for the same kind succeeded, want an error")
	}
}

func registerFailer(r *jobs.Registry, _ *testutil.LogCapture) {
	if err := jobs.AddWorker(r, &failWorker{}); err != nil {
		panic(err)
	}
}

const argumentValue = "argument-value-of-the-job"

// assertLoggedOnce fails unless exactly one entry of the capture speaks of the job of entry, and none holds its
// arguments.
func assertLoggedOnce(t *testing.T, capture *testutil.LogCapture, entry map[string]any) {
	t.Helper()

	var about int

	for _, other := range capture.Entries() {
		if other["job_id"] == entry["job_id"] {
			about++
		}
	}

	if about != 1 {
		t.Errorf("%d log entries about the job, want 1: %s", about, capture.String())
	}

	if capture.Contains(argumentValue) {
		t.Errorf("the log holds an argument of the job: %s", capture.String())
	}
}

// failureEntry waits until the capture holds a log entry with the given message and returns it.
func failureEntry(t *testing.T, capture *testutil.LogCapture, msg string) map[string]any {
	t.Helper()

	deadline := time.Now().Add(waitTimeout)

	for time.Now().Before(deadline) {
		for _, entry := range capture.Entries() {
			if entry["msg"] == msg {
				return entry
			}
		}

		time.Sleep(20 * time.Millisecond)
	}

	t.Fatalf("no %q log entry appeared: %s", msg, capture.String())

	return nil
}

func TestFailedJobIsLoggedWithTheCorrelationID(t *testing.T) {
	t.Parallel()

	f := newFixture(t, registerFailer)
	f.start(t)

	ctx := observability.WithCorrelationID(context.Background(), "req-9")

	if _, err := f.client.Insert(ctx, failArgs{Note: argumentValue}, &river.InsertOpts{MaxAttempts: 1}); err != nil {
		t.Fatalf("Insert: %v", err)
	}

	entry := failureEntry(t, f.capture, "background job failed")

	if entry["correlation_id"] != "req-9" {
		t.Errorf("failure entry correlation_id = %v, want req-9: %v", entry["correlation_id"], entry)
	}

	if entry["job_kind"] != "test_fail" || entry["error"] != "worker failed" {
		t.Errorf("failure entry = %v, want job_kind test_fail and error \"worker failed\"", entry)
	}

	assertLoggedOnce(t, f.capture, entry)
}

func TestPanickedJobIsLoggedWithTheCorrelationID(t *testing.T) {
	t.Parallel()

	f := newFixture(t, registerFailer)
	f.start(t)

	ctx := observability.WithCorrelationID(context.Background(), "req-10")

	args := failArgs{Panic: true, Note: argumentValue}
	if _, err := f.client.Insert(ctx, args, &river.InsertOpts{MaxAttempts: 1}); err != nil {
		t.Fatalf("Insert: %v", err)
	}

	entry := failureEntry(t, f.capture, "background job panicked")

	if entry["correlation_id"] != "req-10" {
		t.Errorf("panic entry correlation_id = %v, want req-10: %v", entry["correlation_id"], entry)
	}

	if entry["panic"] != "worker exploded" {
		t.Errorf("panic entry = %v, want panic \"worker exploded\"", entry)
	}

	assertLoggedOnce(t, f.capture, entry)
}

// Such a job was enqueued by a newer version that runs beside this one, or by one that had another worker.
func TestJobOfAnUnknownKindIsLoggedOnce(t *testing.T) {
	t.Parallel()

	f := newFixture(t, registerFailer)
	f.start(t)

	insertJob(t, f.pool, "test_unknown", "available")

	entry := failureEntry(t, f.capture, "background job failed")

	if entry["job_kind"] != "test_unknown" {
		t.Errorf("failure entry = %v, want job_kind test_unknown", entry)
	}

	assertLoggedOnce(t, f.capture, entry)
}

func TestNewRejectsMissingDependencies(t *testing.T) {
	t.Parallel()

	full := jobs.Config{
		Pool:     testutil.MigratedPool(t),
		Logger:   testutil.NewLogCapture(t).Logger(),
		Random:   clock.NewFakeRandom(),
		Registry: jobs.NewRegistry(),
	}

	cases := map[string]func(*jobs.Config){
		"pool":     func(c *jobs.Config) { c.Pool = nil },
		"logger":   func(c *jobs.Config) { c.Logger = nil },
		"random":   func(c *jobs.Config) { c.Random = nil },
		"registry": func(c *jobs.Config) { c.Registry = nil },
	}

	for name, drop := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			cfg := full
			drop(&cfg)

			if _, err := jobs.New(cfg); err == nil {
				t.Errorf("New without a %s succeeded, want an error", name)
			}
		})
	}
}

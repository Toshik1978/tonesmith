// Package jobs runs ToneSmith's durable background work on River, which keeps its queue in PostgreSQL.
//
// River's schema is part of the goose migrations, so the client never migrates anything. Packages register their
// workers and periodic jobs in a [Registry] and hand it to [New]. Every job carries a correlation ID, that of
// whatever enqueued it or one of its own, and a failed attempt is logged with it.
package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"

	"github.com/Toshik1978/tonesmith/internal/clock"
)

const (
	// queueWorkers is how many jobs run at once.
	queueWorkers = 10

	// jobTimeout is how long one attempt of a job may take before its context is cancelled. It holds for every
	// worker that does not set its own with a Timeout method.
	jobTimeout = time.Minute

	// cancelGrace is the part of the time of a stop that is kept for the jobs cancelled by it to return.
	cancelGrace = 5 * time.Second
)

// Registry collects what the client runs: workers, one per job kind, and periodic jobs. Packages that own a
// kind of job add it here before the client is created.
type Registry struct {
	workers  *river.Workers
	kinds    []string
	periodic []*river.PeriodicJob
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{workers: river.NewWorkers()}
}

// AddWorker registers the worker for the job kind of T. It fails if the kind already has a worker. An attempt of
// its jobs is cancelled after one minute unless the worker has a Timeout method that says otherwise. The text of an
// error it returns is logged and stored, so it must hold no personal data and no secret.
func AddWorker[T river.JobArgs](r *Registry, worker river.Worker[T]) error {
	if err := river.AddWorkerSafely(r.workers, worker); err != nil {
		return fmt.Errorf("registering the worker: %w", err)
	}

	var args T

	r.kinds = append(r.kinds, args.Kind())

	return nil
}

// Kinds returns the job kinds that have a worker, in the order they were registered.
func (r *Registry) Kinds() []string {
	return slices.Clone(r.kinds)
}

// AddPeriodic registers a job that the client enqueues on a schedule.
func (r *Registry) AddPeriodic(job *river.PeriodicJob) {
	r.periodic = append(r.periodic, job)
}

// Config is what [New] needs.
type Config struct {
	// Pool is the connection pool River uses for the queue.
	Pool *pgxpool.Pool
	// Logger receives the entries about failed jobs and River's warnings. It should use
	// observability.WithCorrelation so entries logged with a worker's context carry the correlation ID.
	Logger *slog.Logger
	// Random generates the correlation ID of jobs enqueued without one, such as periodic jobs.
	Random clock.Random
	// Registry holds the workers and periodic jobs to run.
	Registry *Registry
}

// Client is a River client on the pgx v5 driver.
type Client struct {
	river *river.Client[pgx.Tx]
}

// New creates a client. It does not start working; call [Client.Start]. Register the workers first: enqueuing a
// job whose kind has no worker is an error, and Start fails when the registry has no worker at all.
func New(cfg Config) (*Client, error) {
	switch {
	case cfg.Pool == nil:
		return nil, errors.New("creating the job client: no connection pool")
	case cfg.Logger == nil:
		// River would fall back to its own text logger on stdout, bypassing the injected logger.
		return nil, errors.New("creating the job client: no logger")
	case cfg.Random == nil:
		return nil, errors.New("creating the job client: no random source")
	case cfg.Registry == nil:
		return nil, errors.New("creating the job client: no registry")
	}

	riverClient, err := river.NewClient(riverpgxv5.New(cfg.Pool), riverConfig(cfg))
	if err != nil {
		return nil, fmt.Errorf("creating the job client: %w", err)
	}

	return &Client{river: riverClient}, nil
}

// riverConfig returns what River is configured with for cfg, a checked Config.
func riverConfig(cfg Config) *river.Config {
	return &river.Config{
		ErrorHandler: failureLogger{logger: cfg.Logger},
		JobTimeout:   jobTimeout,
		Logger:       riverLogger(cfg.Logger),
		Plugins:      []rivertype.Plugin{newCorrelation(cfg.Random)},
		// River rebuilds the indexes of its job table every day unless the list of them is empty (nil means all).
		// That needs ownership of the indexes, which the service need not have, and the few jobs it runs do not
		// bloat them.
		ReindexerIndexNames: []string{},
		PeriodicJobs:        cfg.Registry.periodic,
		Queues:              map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: queueWorkers}},
		Workers:             cfg.Registry.workers,
	}
}

// Start begins fetching and working jobs. The context bounds the start-up only: when it ends while Start still
// waits, for example for the database, Start fails and leaves nothing running. Once Start has returned, ending the
// context changes nothing; use [Client.Stop] to stop.
func (c *Client) Start(ctx context.Context) error {
	// River treats the start context as the lifetime of the client and of its jobs. So it gets a context of its own,
	// which ctx cancels only until the start is over.
	lifetime, cancel := context.WithCancel(context.WithoutCancel(ctx))
	unlink := context.AfterFunc(ctx, cancel)

	err := c.river.Start(lifetime)

	// unlink fails when ctx has ended, and then the client, if it started at all, is on its way down.
	ended := !unlink()

	switch {
	case ended:
		return fmt.Errorf("starting the job client: %w", errors.Join(ctx.Err(), err, c.abandonStart(ctx)))
	case err != nil:
		cancel()

		return fmt.Errorf("starting the job client: %w", err)
	default:
		return nil
	}
}

// Stop stops fetching new jobs and waits for the running ones to finish. The deadline of ctx bounds the whole stop:
// jobs that still run shortly before it have their contexts cancelled, and Stop waits until the deadline for them to
// return. The returned error then wraps context.DeadlineExceeded, so callers can tell a clean stop from a forced one.
func (c *Client) Stop(ctx context.Context) error {
	drainCtx, cancel := drainContext(ctx)
	defer cancel()

	err := c.river.Stop(drainCtx)
	if err == nil {
		return nil
	}

	if cancelErr := c.river.StopAndCancel(ctx); cancelErr != nil {
		err = errors.Join(err, fmt.Errorf("jobs did not return after being cancelled: %w", cancelErr))
	}

	return fmt.Errorf("jobs still running at the stop deadline were cancelled: %w", err)
}

// drainContext returns the context that bounds the wait for running jobs to finish by themselves. It ends
// cancelGrace before ctx does, or half of the remaining time before it when ctx has less than twice that left.
func drainContext(ctx context.Context) (context.Context, context.CancelFunc) {
	deadline, ok := ctx.Deadline()
	if !ok {
		return context.WithCancel(ctx)
	}

	return context.WithDeadline(ctx, deadline.Add(-min(cancelGrace, time.Until(deadline)/2)))
}

// Insert enqueues a job. The job carries the correlation ID of ctx in its metadata, or a new one if ctx has none.
func (c *Client) Insert(
	ctx context.Context,
	args river.JobArgs,
	opts *river.InsertOpts,
) (*rivertype.JobInsertResult, error) {
	result, err := c.river.Insert(ctx, args, opts)
	if err != nil {
		return nil, fmt.Errorf("enqueuing a %s job: %w", args.Kind(), err)
	}

	return result, nil
}

// abandonStart waits for a client whose start context has ended to be gone. It returns at once when it never started.
func (c *Client) abandonStart(ctx context.Context) error {
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cancelGrace)
	defer cancel()

	return c.river.Stop(stopCtx) //nolint:wrapcheck // Start wraps it.
}

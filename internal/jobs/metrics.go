package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

const (
	// DefaultMetricsTimeout bounds the query that a scrape of the jobs metric makes.
	DefaultMetricsTimeout = 2 * time.Second

	// State label values of the jobs metric, as the query that counts the jobs returns them. A discarded job is not
	// run again and stays counted until River removes it, after its default retention of 7 days: the service sets
	// none of its own.
	jobStateQueued  = "queued"
	jobStateRunning = "running"
	jobStateFailed  = "failed"
)

// jobStates are the values of the state label, which every kind has a series for.
//
//nolint:gochecknoglobals // A read-only lookup table.
var jobStates = []string{jobStateQueued, jobStateRunning, jobStateFailed}

// MetricsConfig is what [RegisterMetrics] needs.
type MetricsConfig struct {
	// DB is the database with River's tables.
	DB *pgxpool.Pool
	// Kinds are the job kinds that have a worker (see [Registry.Kinds]). They get a series for every state even
	// when no job of the kind is in River's table, so that a kind that has never run is a zero, not an absence.
	Kinds []string
	// Timeout bounds the query of one scrape. It is [DefaultMetricsTimeout] when zero.
	Timeout time.Duration
	// Logger receives a warning when a scrape cannot read the jobs.
	Logger *slog.Logger
}

// jobsCollector reads River's job table when it is scraped, so the numbers are exactly what the queue holds at that
// moment, whichever instance enqueued or ran the jobs.
type jobsCollector struct {
	db      *pgxpool.Pool
	kinds   []string
	timeout time.Duration
	logger  *slog.Logger

	jobs     *prometheus.Desc
	failures *prometheus.Desc
	// errors counts the scrapes that could not read the table.
	errors atomic.Uint64
}

// RegisterMetrics registers the background-job metrics on registry:
//
//   - jobs{kind,state}, a gauge of the River jobs now in the queue, by job kind and state: queued (available or
//     scheduled), running, or failed (retryable or discarded). The labels are job kinds and fixed states, never
//     anything taken from a job's arguments.
//   - jobs_collection_errors_total, a counter of the scrapes that could not read the jobs.
//
// The query runs within cfg.Timeout at every scrape. When it fails, because the database is down or slow, the
// scrape is not failed: the jobs series are left out of it (a stale or invented number would be worse than none), the
// error counter rises and a warning is logged, so the other metrics are still served. It fails when registry already
// holds the metrics.
func RegisterMetrics(registry prometheus.Registerer, cfg MetricsConfig) error {
	switch {
	case cfg.DB == nil:
		return errors.New("registering the job metrics: no database")
	case cfg.Logger == nil:
		return errors.New("registering the job metrics: no logger")
	}

	c := &jobsCollector{
		db:      cfg.DB,
		kinds:   slices.Clone(cfg.Kinds),
		timeout: cfg.Timeout,
		logger:  cfg.Logger,
		jobs: prometheus.NewDesc("jobs",
			"Background jobs in the queue, by kind and state: queued, running or failed.",
			[]string{"kind", "state"}, nil),
		failures: prometheus.NewDesc("jobs_collection_errors_total",
			"Scrapes that could not read the background jobs from the database.", nil, nil),
	}

	if c.timeout <= 0 {
		c.timeout = DefaultMetricsTimeout
	}

	if err := registry.Register(c); err != nil {
		return fmt.Errorf("registering the job metrics: %w", err)
	}

	return nil
}

// Describe sends the descriptors of the metrics.
func (c *jobsCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.jobs

	ch <- c.failures
}

// Collect sends the jobs gauge, unless the table cannot be read, and the error counter.
func (c *jobsCollector) Collect(ch chan<- prometheus.Metric) {
	counts, err := c.count()
	if err != nil {
		c.errors.Add(1)
		c.logger.Warn("reading the background jobs for the metrics failed", slog.Any("error", err))
	} else {
		for _, kind := range slices.Sorted(maps.Keys(counts)) {
			for _, state := range jobStates {
				ch <- prometheus.MustNewConstMetric(c.jobs, prometheus.GaugeValue, counts[kind][state], kind, state)
			}
		}
	}

	ch <- prometheus.MustNewConstMetric(c.failures, prometheus.CounterValue, float64(c.errors.Load()))
}

// count returns the jobs by kind and state, with every state of every registered kind present.
func (c *jobsCollector) count() (map[string]map[string]float64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
	defer cancel()

	rows, err := dbq.New(c.db).CountJobs(ctx)
	if err != nil {
		return nil, fmt.Errorf("counting the jobs: %w", err)
	}

	counts := make(map[string]map[string]float64, len(c.kinds))
	for _, kind := range c.kinds {
		counts[kind] = map[string]float64{}
	}

	for _, row := range rows {
		if counts[row.Kind] == nil {
			counts[row.Kind] = map[string]float64{}
		}

		counts[row.Kind][row.JobState] = float64(row.Jobs)
	}

	return counts, nil
}

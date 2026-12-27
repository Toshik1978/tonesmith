package jobs_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"github.com/Toshik1978/tonesmith/internal/jobs"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// insertJob inserts a River job of kind in state. A job that is finished needs finalized_at to satisfy River's check.
func insertJob(t *testing.T, pool *pgxpool.Pool, kind, state string) {
	t.Helper()

	_, err := pool.Exec(context.Background(), `
		INSERT INTO river_job (kind, state, args, max_attempts, finalized_at)
		VALUES ($1, $2::river_job_state, '{}', 3,
			CASE WHEN $2 IN ('cancelled', 'completed', 'discarded') THEN now() END)`, kind, state)
	if err != nil {
		t.Fatalf("inserting a %s job in state %s: %v", kind, state, err)
	}
}

// metricsFixture is a migrated database with the job metrics registered on a fresh registry.
type metricsFixture struct {
	pool     *pgxpool.Pool
	registry *prometheus.Registry
}

func newMetricsFixture(t *testing.T, cfg jobs.MetricsConfig) *metricsFixture {
	t.Helper()

	pool := testutil.MigratedPool(t)
	registry := prometheus.NewRegistry()

	cfg.DB = pool
	if cfg.Logger == nil {
		cfg.Logger = testutil.NewLogCapture(t).Logger()
	}

	if err := jobs.RegisterMetrics(registry, cfg); err != nil {
		t.Fatalf("RegisterMetrics: %v", err)
	}

	return &metricsFixture{pool: pool, registry: registry}
}

// scrape scrapes the registry the way the metrics listener does: a scrape that fails fails the test.
func (f *metricsFixture) scrape(t *testing.T) []*dto.MetricFamily {
	t.Helper()

	families, err := f.registry.Gather()
	if err != nil {
		t.Fatalf("a scrape failed: %v", err)
	}

	return families
}

// jobCounts scrapes and returns the jobs gauge as kind -> state -> value, with the value of the error counter.
func (f *metricsFixture) jobCounts(t *testing.T) (counts map[string]map[string]float64, collectionErrors float64) {
	t.Helper()

	for _, family := range f.scrape(t) {
		switch family.GetName() {
		case "jobs":
			counts = map[string]map[string]float64{}

			for _, metric := range family.GetMetric() {
				got := map[string]string{}
				for _, label := range metric.GetLabel() {
					got[label.GetName()] = label.GetValue()
				}

				if len(got) != 2 {
					t.Errorf("jobs labels = %v, want only kind and state", got)
				}

				if counts[got["kind"]] == nil {
					counts[got["kind"]] = map[string]float64{}
				}

				counts[got["kind"]][got["state"]] = metric.GetGauge().GetValue()
			}
		case "jobs_collection_errors_total":
			collectionErrors = family.GetMetric()[0].GetCounter().GetValue()
		}
	}

	return counts, collectionErrors
}

func TestJobsMetricCountsJobsByKindAndState(t *testing.T) {
	t.Parallel()

	f := newMetricsFixture(t, jobs.MetricsConfig{Kinds: []string{"quiet_kind"}})

	for _, job := range []struct{ kind, state string }{
		{"mail", "available"},
		{"mail", "available"},
		{"mail", "scheduled"},
		{"mail", "running"},
		{"mail", "retryable"},
		{"mail", "discarded"},
		{"mail", "discarded"},
		{"mail", "completed"},
		{"mail", "cancelled"},
		{"mail", "pending"},
		{"sync", "running"},
	} {
		insertJob(t, f.pool, job.kind, job.state)
	}

	want := map[string]map[string]float64{
		"mail":       {"queued": 3, "running": 1, "failed": 3},
		"sync":       {"queued": 0, "running": 1, "failed": 0},
		"quiet_kind": {"queued": 0, "running": 0, "failed": 0},
	}

	got, collectionErrors := f.jobCounts(t)
	if len(got) != len(want) {
		t.Errorf("jobs kinds = %v, want %v", got, want)
	}

	for kind, states := range want {
		for state, value := range states {
			if got[kind][state] != value {
				t.Errorf("jobs{kind=%q,state=%q} = %v, want %v", kind, state, got[kind][state], value)
			}
		}
	}

	if collectionErrors != 0 {
		t.Errorf("collection errors = %v after a good scrape, want 0", collectionErrors)
	}
}

func TestJobsMetricFollowsTheQueueBetweenScrapes(t *testing.T) {
	t.Parallel()

	f := newMetricsFixture(t, jobs.MetricsConfig{})

	insertJob(t, f.pool, "mail", "available")

	if counts, _ := f.jobCounts(t); counts["mail"]["queued"] != 1 {
		t.Fatalf("queued = %v, want 1", counts["mail"]["queued"])
	}

	if _, err := f.pool.Exec(context.Background(), "DELETE FROM river_job"); err != nil {
		t.Fatalf("emptying the queue: %v", err)
	}

	// A kind that is not registered and has no jobs left leaves no series behind.
	if got, _ := f.jobCounts(t); len(got) != 0 {
		t.Errorf("jobs after the queue emptied = %v, want no series", got)
	}
}

func TestJobsMetricSkipsTheSeriesAndCountsAnErrorWhenTheDatabaseFails(t *testing.T) {
	t.Parallel()

	f := newMetricsFixture(t, jobs.MetricsConfig{Kinds: []string{"mail"}})
	f.pool.Close()

	// The scrape itself succeeds, so the rest of the registry is still served.
	got, collectionErrors := f.jobCounts(t)
	if got != nil {
		t.Errorf("jobs = %v while the database is down, want no series", got)
	}

	if collectionErrors != 1 {
		t.Errorf("collection errors = %v after one failed scrape, want 1", collectionErrors)
	}
}

func TestJobsMetricGivesUpWhenTheDatabaseIsSlow(t *testing.T) {
	t.Parallel()

	f := newMetricsFixture(t, jobs.MetricsConfig{Timeout: 200 * time.Millisecond})

	// An open transaction that holds the table exclusively makes the scrape's query wait.
	tx, err := f.pool.Begin(context.Background())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })

	if _, err = tx.Exec(context.Background(), "LOCK TABLE river_job IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatalf("locking the job table: %v", err)
	}

	start := time.Now()

	got, collectionErrors := f.jobCounts(t)
	if got != nil {
		t.Errorf("jobs = %v while the table is locked, want no series", got)
	}

	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("the scrape took %v, want it bounded by the timeout", elapsed)
	}

	if collectionErrors != 1 {
		t.Errorf("collection errors = %v, want 1", collectionErrors)
	}
}

func TestRegisterMetricsRejectsMissingDependencies(t *testing.T) {
	t.Parallel()

	full := jobs.MetricsConfig{DB: testutil.MigratedPool(t), Logger: testutil.NewLogCapture(t).Logger()}

	for name, drop := range map[string]func(*jobs.MetricsConfig){
		"database": func(c *jobs.MetricsConfig) { c.DB = nil },
		"logger":   func(c *jobs.MetricsConfig) { c.Logger = nil },
	} {
		cfg := full
		drop(&cfg)

		if err := jobs.RegisterMetrics(prometheus.NewRegistry(), cfg); err == nil {
			t.Errorf("RegisterMetrics without a %s succeeded, want an error", name)
		}
	}
}

func TestRegisterMetricsFailsWhenTheMetricIsAlreadyRegistered(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()
	cfg := jobs.MetricsConfig{DB: testutil.MigratedPool(t), Logger: testutil.NewLogCapture(t).Logger()}

	if err := jobs.RegisterMetrics(registry, cfg); err != nil {
		t.Fatalf("first RegisterMetrics: %v", err)
	}

	if err := jobs.RegisterMetrics(registry, cfg); err == nil {
		t.Error("second RegisterMetrics succeeded, want an error")
	}
}

func TestRegistryKindsListsTheRegisteredWorkers(t *testing.T) {
	t.Parallel()

	registry := jobs.NewRegistry()
	if err := jobs.AddWorker(registry, &echoWorker{}); err != nil {
		t.Fatalf("AddWorker: %v", err)
	}

	if got := registry.Kinds(); !slices.Equal(got, []string{"test_echo"}) {
		t.Errorf("Kinds() = %v, want [test_echo]", got)
	}
}

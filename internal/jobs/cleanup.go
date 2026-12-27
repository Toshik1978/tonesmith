package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

const (
	// CleanupKind is the kind of the periodic job that removes expired data.
	CleanupKind = "cleanup_expired"

	// CleanupInterval is how often the cleanup runs, and once when the client starts.
	CleanupInterval = time.Hour

	// securityEventRetention is how long security events are kept.
	securityEventRetention = 180 * 24 * time.Hour

	// throttleWindow is the time within which failed sign-ins are counted together, and for which the count of a
	// blocked client is remembered after its block.
	throttleWindow = 15 * time.Minute

	// cleanupAttempts bounds the retries of a failing run. The schedule is the lasting retry: with River's default of
	// 25 attempts and its growing waits, a failing run would hold the next ones back for days.
	cleanupAttempts = 5
)

// CleanupArgs are the arguments of the cleanup job: none, as it works on whatever has expired by the time it runs.
type CleanupArgs struct{}

// Kind returns [CleanupKind].
func (CleanupArgs) Kind() string { return CleanupKind }

// CleanupWorker removes what has expired: sessions past their idle or absolute expiry, one-time links past theirs
// (whether used, revoked or untouched), OpenID Connect sign-in flows, sign-ins that wait for a code and passkey
// ceremonies past theirs, sign-in throttle rows whose window and last block are over, marks of refusals whose period
// has ended, and security events older than 180 days. A sign-in flow refers to its session or link and goes with it,
// so it is not counted then.
//
// Each kind is removed by one statement, not in batches: the sets are small, as they grow with users and failed
// sign-ins. The time comes from the injected clock, not from the database.
type CleanupWorker struct {
	river.WorkerDefaults[CleanupArgs]

	db     *store.DB
	clock  clock.Clock
	logger *slog.Logger
}

// NewCleanupWorker returns a worker that cleans db, reading the time from clk and logging to logger.
func NewCleanupWorker(db *store.DB, clk clock.Clock, logger *slog.Logger) *CleanupWorker {
	return &CleanupWorker{db: db, clock: clk, logger: logger}
}

// Work removes everything that has expired and, when every delete succeeded, logs how many rows of each kind it
// removed. A failing statement does not keep the others from running; the error is returned so River logs the failure
// with its reasons and retries, which is safe as every delete is idempotent. A failed run logs no summary: its zero
// for the kind that failed would read as "nothing to remove".
func (w *CleanupWorker) Work(ctx context.Context, _ *river.Job[CleanupArgs]) error {
	now, queries := w.clock.Now(), dbq.New(w.db)

	sessions, sessionsErr := queries.DeleteExpiredSessions(ctx, now)
	links, linksErr := queries.DeleteExpiredOneTimeLinks(ctx, now)
	flows, flowsErr := queries.DeleteExpiredOidcFlows(ctx, now)
	started, startedErr := queries.DeleteExpiredStartedSignIns(ctx, now)
	ceremonies, ceremoniesErr := queries.DeleteExpiredPasskeyCeremonies(ctx, now)
	throttles, throttlesErr := queries.DeleteQuietAuthThrottles(ctx, now.Add(-throttleWindow))
	marks, marksErr := queries.DeleteEndedRecordedRefusals(ctx, now)
	events, eventsErr := queries.DeleteSecurityEventsBefore(ctx, now.Add(-securityEventRetention))

	err := errors.Join(
		wrapCleanup("sessions", sessionsErr),
		wrapCleanup("one-time links", linksErr),
		wrapCleanup("sign-in flows", flowsErr),
		wrapCleanup("started sign-ins", startedErr),
		wrapCleanup("passkey ceremonies", ceremoniesErr),
		wrapCleanup("sign-in throttle rows", throttlesErr),
		wrapCleanup("refusal marks", marksErr),
		wrapCleanup("security events", eventsErr),
	)
	if err != nil {
		return err
	}

	w.logger.InfoContext(ctx, "expired data removed",
		slog.Int64("sessions_deleted", sessions),
		slog.Int64("links_deleted", links),
		slog.Int64("oidc_flows_deleted", flows),
		slog.Int64("started_sign_ins_deleted", started),
		slog.Int64("passkey_ceremonies_deleted", ceremonies),
		slog.Int64("throttle_rows_deleted", throttles),
		slog.Int64("refusal_marks_deleted", marks),
		slog.Int64("security_events_deleted", events),
	)

	return nil
}

// wrapCleanup says which kind of row a failed delete concerned; nil stays nil.
func wrapCleanup(what string, err error) error {
	if err == nil {
		return nil
	}

	return fmt.Errorf("removing expired %s: %w", what, err)
}

// RegisterCleanup adds the cleanup worker, and the periodic job that enqueues it hourly and when the client starts,
// to r. Several instances can run the same schedule: River enqueues periodic jobs only from the instance that is
// the elected leader, and the job is unique while another cleanup is still waiting or running, so a leader change
// or a restart never doubles the work.
func RegisterCleanup(r *Registry, db *store.DB, clk clock.Clock, logger *slog.Logger) error {
	switch {
	case db == nil:
		return errors.New("registering the cleanup: no database")
	case clk == nil:
		return errors.New("registering the cleanup: no clock")
	case logger == nil:
		return errors.New("registering the cleanup: no logger")
	}

	if err := AddWorker(r, NewCleanupWorker(db, clk, logger)); err != nil {
		return fmt.Errorf("registering the cleanup: %w", err)
	}

	r.AddPeriodic(river.NewPeriodicJob(
		river.PeriodicInterval(CleanupInterval),
		func() (river.JobArgs, *river.InsertOpts) {
			// Not the finished states: the next hour's job must be allowed once this one is done.
			return CleanupArgs{}, &river.InsertOpts{
				MaxAttempts: cleanupAttempts,
				UniqueOpts:  river.UniqueOpts{ByState: unfinishedStates()},
			}
		},
		&river.PeriodicJobOpts{RunOnStart: true},
	))

	return nil
}

// unfinishedStates are the job states in which a job that is unique blocks another of its kind: waiting, running or
// about to be retried, but not finished. River's default includes completed jobs, which would keep a job that ran
// within their retention from being enqueued again.
func unfinishedStates() []rivertype.JobState {
	return []rivertype.JobState{
		rivertype.JobStateAvailable,
		rivertype.JobStatePending,
		rivertype.JobStateRetryable,
		rivertype.JobStateRunning,
		rivertype.JobStateScheduled,
	}
}

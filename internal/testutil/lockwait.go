package testutil

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// waitingStatementTimeout is how long WaitForLockWait looks for a waiting statement before it fails the test. One
	// that is about to wait needs milliseconds; the limit only keeps a broken test from hanging.
	waitingStatementTimeout = 30 * time.Second
	waitingStatementPoll    = 2 * time.Millisecond
)

// WaitForLockWait blocks until a statement in the database of pool waits for a lock that another transaction holds, and
// fails the test if none does within a generous limit. A test uses it to know that the code under test is inside the
// database, held there, before it cancels the request: waiting for the state itself, not for a time, makes the test
// independent of the speed of the machine.
func WaitForLockWait(tb testing.TB, pool *pgxpool.Pool) {
	tb.Helper()

	ctx, cancel := context.WithTimeout(tb.Context(), waitingStatementTimeout)
	defer cancel()

	ticker := time.NewTicker(waitingStatementPoll)
	defer ticker.Stop()

	for {
		var waiting int

		err := pool.QueryRow(ctx, `
			SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting)
		if err != nil {
			tb.Fatalf("looking for a statement that waits for a lock: %v", err)
		}

		if waiting > 0 {
			return
		}

		select {
		case <-ticker.C:
		case <-ctx.Done():
			tb.Fatalf("no statement waited for a lock within %v", waitingStatementTimeout)
		}
	}
}

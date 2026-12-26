package testutil

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// lockPollInterval is how often AwaitLockWaiters counts the waiting connections.
	lockPollInterval = 5 * time.Millisecond
	// lockWaitTimeout is how long AwaitLockWaiters waits for the connections to wait.
	lockWaitTimeout = 10 * time.Second
)

// ErrNoEntropy is the error of [FailingRandom].
var ErrNoEntropy = errors.New("entropy exhausted")

// FailingRandom is a clock.Random whose every read fails with [ErrNoEntropy].
type FailingRandom struct{}

// Bytes implements clock.Random.
func (FailingRandom) Bytes(int) ([]byte, error) { return nil, ErrNoEntropy }

// AwaitLockWaiters waits until n connections to the database of pool are waiting for a lock, and fails the test
// when they do not within ten seconds.
func AwaitLockWaiters(tb testing.TB, pool *pgxpool.Pool, n int) {
	tb.Helper()

	const query = `SELECT count(*) FROM pg_stat_activity
		WHERE datname = current_database() AND wait_event_type = 'Lock'`

	for deadline := time.Now().Add(lockWaitTimeout); time.Now().Before(deadline); time.Sleep(lockPollInterval) {
		var waiting int
		if err := pool.QueryRow(context.Background(), query).Scan(&waiting); err != nil {
			tb.Fatalf("counting the lock waiters: %v", err)
		}

		if waiting >= n {
			return
		}
	}

	tb.Fatalf("%d connections never waited for a lock together", n)
}

package testutil_test

import (
	"context"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

func TestAwaitLockWaitersReturnsOnceAConnectionWaits(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	ctx := t.Context()

	const lock = `SELECT pg_advisory_xact_lock(1)`

	holder, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}

	defer holder.Rollback(context.Background())

	if _, err = holder.Exec(ctx, lock); err != nil {
		t.Fatal(err)
	}

	var (
		wg      sync.WaitGroup
		waitErr error
	)

	finished := make(chan struct{})

	wg.Go(func() {
		defer close(finished)

		waitErr = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			_, execErr := tx.Exec(ctx, lock)

			return execErr //nolint:wrapcheck // checked below
		})
	})

	testutil.AwaitLockWaiters(t, pool, 1)

	select {
	case <-finished:
		t.Fatal("the waiting transaction finished while the lock was held")
	default:
	}

	if err = holder.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	wg.Wait()

	if waitErr != nil {
		t.Errorf("the waiting transaction = %v, want it to finish once the lock is released", waitErr)
	}
}

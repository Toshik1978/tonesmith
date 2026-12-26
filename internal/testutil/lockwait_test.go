package testutil_test

import (
	"context"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

func TestWaitForLockWaitReturnsOnceAStatementWaits(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	ctx := context.Background()

	if _, err := pool.Exec(ctx, "CREATE TABLE held (id int)"); err != nil {
		t.Fatalf("creating the table: %v", err)
	}

	holder, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	defer holder.Rollback(ctx)

	if _, err = holder.Exec(ctx, "LOCK TABLE held IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatalf("locking the table: %v", err)
	}

	waiter := make(chan error, 1)

	go func() {
		var n int

		waiter <- pool.QueryRow(ctx, "SELECT count(*) FROM held").Scan(&n)
	}()

	testutil.WaitForLockWait(t, pool)

	if err = holder.Rollback(ctx); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	if err = <-waiter; err != nil {
		t.Errorf("the statement that waited: %v", err)
	}
}

package testutil_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

func currentDatabase(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()

	var name string
	if err := pool.QueryRow(context.Background(), "SELECT current_database()").Scan(&name); err != nil {
		t.Fatalf("reading the database name: %v", err)
	}

	return name
}

func TestMigratedPoolHasTheMigratedSchema(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)

	var applied int
	err := pool.QueryRow(context.Background(),
		"SELECT count(*) FROM goose_db_version WHERE is_applied AND version_id = 1").Scan(&applied)
	if err != nil {
		t.Fatalf("reading goose_db_version: %v", err)
	}

	if applied != 1 {
		t.Errorf("migration 1 is recorded %d times, want once", applied)
	}
}

func TestMigratedPoolsAreIsolatedFromEachOther(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	first := testutil.MigratedPool(t)
	second := testutil.MigratedPool(t)

	if currentDatabase(t, first) == currentDatabase(t, second) {
		t.Fatal("two calls returned the same database")
	}

	if _, err := first.Exec(ctx, "CREATE TABLE only_in_first (id int)"); err != nil {
		t.Fatalf("creating a table: %v", err)
	}

	var regclass *string
	if err := second.QueryRow(ctx, "SELECT to_regclass('only_in_first')::text").Scan(&regclass); err != nil {
		t.Fatalf("looking the table up: %v", err)
	}

	if regclass != nil {
		t.Errorf("the table created in the first database is visible in the second: %s", *regclass)
	}
}

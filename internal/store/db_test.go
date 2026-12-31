package store_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

func openPool(t *testing.T, databaseURL string, maxConns int) *pgxpool.Pool {
	t.Helper()

	pool, err := store.Open(context.Background(), databaseURL, maxConns)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	t.Cleanup(pool.Close)

	return pool
}

// wantMigrations are the embedded migrations in version order. A new migration file is added here.
func wantMigrations() []string {
	return []string{
		"00001_baseline.sql",
		"00002_river.sql",
		"00003_accounts.sql",
		"00004_library.sql",
		"00005_songs.sql",
	}
}

// wantApplied is the state after migrating a new database: every embedded migration applied exactly once.
func wantApplied() map[int64]int {
	applied := map[int64]int{}
	for i := range wantMigrations() {
		applied[int64(i)+1] = 1
	}

	return applied
}

// appliedVersions returns how many times each migration version is recorded as applied.
func appliedVersions(t *testing.T, pool *pgxpool.Pool) map[int64]int {
	t.Helper()

	rows, err := pool.Query(context.Background(),
		"SELECT version_id FROM goose_db_version WHERE is_applied AND version_id > 0")
	if err != nil {
		t.Fatalf("reading goose_db_version: %v", err)
	}
	defer rows.Close()

	counts := map[int64]int{}

	for rows.Next() {
		var version int64
		if err = rows.Scan(&version); err != nil {
			t.Fatalf("scanning version: %v", err)
		}

		counts[version]++
	}

	if err = rows.Err(); err != nil {
		t.Fatalf("iterating versions: %v", err)
	}

	return counts
}

func TestMigrateAppliesEmbeddedMigrationsAndIsIdempotent(t *testing.T) {
	t.Parallel()

	pool := openPool(t, testutil.ScratchDatabase(t), 4)
	capture := testutil.NewLogCapture(t)

	if err := store.Migrate(context.Background(), pool, capture.Logger()); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}

	if got := appliedVersions(t, pool); !maps.Equal(got, wantApplied()) {
		t.Fatalf("applied versions after first run = %v, want %v", got, wantApplied())
	}

	for _, name := range wantMigrations() {
		if !capture.Contains(name) {
			t.Errorf("log does not mention the applied migration %s: %s", name, capture.String())
		}
	}

	if err := store.Migrate(context.Background(), pool, capture.Logger()); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}

	if got := appliedVersions(t, pool); !maps.Equal(got, wantApplied()) {
		t.Errorf("applied versions after second run = %v, want %v", got, wantApplied())
	}
}

// An older version of the service on the schema of a newer one would go wrong later, so it refuses and changes nothing.
func TestMigrateRefusesASchemaThatIsNewerThanTheService(t *testing.T) {
	t.Parallel()

	pool := openPool(t, testutil.MigratedDatabase(t), 2)

	_, err := pool.Exec(context.Background(),
		"INSERT INTO goose_db_version (version_id, is_applied) VALUES (4711, true)")
	if err != nil {
		t.Fatalf("recording a newer migration: %v", err)
	}

	before := appliedVersions(t, pool)
	capture := testutil.NewLogCapture(t)

	err = store.Migrate(context.Background(), pool, capture.Logger())
	if !errors.Is(err, store.ErrSchemaTooNew) {
		t.Fatalf("Migrate = %v, want ErrSchemaTooNew", err)
	}

	for _, version := range []string{"migration 4711", fmt.Sprintf("migration %d", len(wantApplied()))} {
		if !strings.Contains(err.Error(), version) {
			t.Errorf("the error does not name %s: %v", version, err)
		}
	}

	if capture.Contains("up to date") {
		t.Errorf("the log calls the schema up to date: %s", capture.String())
	}

	if got := appliedVersions(t, pool); !maps.Equal(got, before) {
		t.Errorf("applied versions = %v, want them left at %v", got, before)
	}
}

// The way back of every migration removes exactly what its way up created, so the migrations can be applied again.
func TestEveryMigrationReverts(t *testing.T) {
	t.Parallel()

	pool := openPool(t, testutil.MigratedDatabase(t), 2)
	db := stdlib.OpenDB(*pool.Config().ConnConfig.Copy())

	defer func() { _ = db.Close() }()

	provider, err := goose.NewProvider(goose.DialectPostgres, db, os.DirFS("migrations"))
	if err != nil {
		t.Fatalf("creating the provider: %v", err)
	}

	ctx := context.Background()
	before := countTables(t, pool)

	if _, err = provider.DownTo(ctx, 0); err != nil {
		t.Fatalf("reverting every migration: %v", err)
	}

	if left := countTables(t, pool); left != 0 {
		t.Errorf("%d tables are left after reverting every migration, want none", left)
	}

	if _, err = provider.Up(ctx); err != nil {
		t.Fatalf("applying the migrations again: %v", err)
	}

	if after := countTables(t, pool); after != before {
		t.Errorf("%d tables after applying the migrations again, want %d", after, before)
	}
}

// countTables returns the number of tables that the migrations made.
func countTables(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()

	var n int

	err := pool.QueryRow(context.Background(), `SELECT count(*) FROM pg_tables
		WHERE schemaname = 'public' AND tablename <> 'goose_db_version'`).Scan(&n)
	if err != nil {
		t.Fatalf("counting the tables: %v", err)
	}

	return n
}

func TestMigrateOnSeveralConnectionsAtOnceAppliesOnce(t *testing.T) {
	t.Parallel()

	databaseURL := testutil.ScratchDatabase(t)

	const instances = 6

	var (
		wg   sync.WaitGroup
		errs = make([]error, instances)
	)

	for i := range instances {
		wg.Go(func() {
			pool, err := store.Open(context.Background(), databaseURL, 3)
			if err != nil {
				errs[i] = err

				return
			}
			defer pool.Close()

			errs[i] = store.Migrate(context.Background(), pool, testutil.NewLogCapture(t).Logger())
		})
	}

	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("instance %d: %v", i, err)
		}
	}

	if got := appliedVersions(t, openPool(t, databaseURL, 1)); !maps.Equal(got, wantApplied()) {
		t.Errorf("applied versions = %v, want %v", got, wantApplied())
	}
}

func TestMigrateWorksWithASingleConnectionPool(t *testing.T) {
	t.Parallel()

	pool := openPool(t, testutil.ScratchDatabase(t), 1)

	if err := store.Migrate(context.Background(), pool, testutil.NewLogCapture(t).Logger()); err != nil {
		t.Fatalf("Migrate with MaxConns=1: %v", err)
	}

	if got := appliedVersions(t, pool); !maps.Equal(got, wantApplied()) {
		t.Errorf("applied versions = %v, want %v", got, wantApplied())
	}
}

func TestOpenHonoursMaxConns(t *testing.T) {
	t.Parallel()

	pool := openPool(t, testutil.ScratchDatabase(t), 7)

	if got := pool.Config().MaxConns; got != 7 {
		t.Errorf("MaxConns = %d, want 7", got)
	}
}

func TestOpenErrorsNeverContainThePassword(t *testing.T) {
	t.Parallel()

	const password = "s3cr3tpassw0rd"

	for name, databaseURL := range map[string]string{
		"unreachable": "postgres://tonesmith:" + password + "@127.0.0.1:1/tonesmith?sslmode=disable&connect_timeout=2",
		"malformed":   "postgres://tonesmith:" + password + "@127.0.0.1:1/tonesmith?sslmode=bogus",
		"malformed, with blanks around the equals sign": "host=127.0.0.1 password = " + password + " sslmode=bogus",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			pool, err := store.Open(context.Background(), databaseURL, 2)
			if err == nil {
				pool.Close()
				t.Fatal("Open succeeded, want an error")
			}

			if strings.Contains(err.Error(), password) {
				t.Errorf("error leaks the password: %v", err)
			}
		})
	}
}

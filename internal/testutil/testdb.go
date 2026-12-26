package testutil

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/store"
)

const (
	// templatePrefix starts the name of the migrated template database; the migration fingerprint follows it, so
	// test binaries built with different migration sets never share (or fight over) a template.
	templatePrefix = "ts_tmpl_"
	// buildingSuffix marks a template that is still being built. The finished template appears under its final
	// name by a rename, so no one ever clones a half-migrated database.
	buildingSuffix = "_building"
	// templateLockKey is the PostgreSQL advisory lock that serializes template builds across test binaries.
	templateLockKey = 0x544f4e45_54504c // "TONE" "TPL"

	templateBuildTimeout = 2 * time.Minute
	// abandonedAfter is the age at which a test database can only be one that a killed run left behind.
	abandonedAfter    = 24 * time.Hour
	pooledConnections = 8
)

// sharedTemplate is built at most once per test binary.
//
//nolint:gochecknoglobals // A process-wide once is the point: every test shares the one template build.
var sharedTemplate struct {
	once sync.Once
	name string
	err  error
}

// MigratedDatabase returns the URL of a fresh database with every migration applied, cloned from a migrated
// template and dropped when the test ends. Each call returns a different database, so tests may run in parallel.
// The test is skipped when TONESMITH_TEST_DATABASE_URL is unset. The URL, which carries the server's password, is
// registered with the leak audit, so a package that uses test databases must run it (see [RunWithLeakAudit]).
func MigratedDatabase(tb testing.TB) string {
	tb.Helper()

	adminURL := requireAdminURL(tb)

	sharedTemplate.once.Do(func() {
		sharedTemplate.name = templateName()

		ctx, cancel := context.WithTimeout(context.Background(), templateBuildTimeout)
		defer cancel()

		sharedTemplate.err = ensureTemplate(ctx, adminURL, sharedTemplate.name)
	})

	if sharedTemplate.err != nil {
		tb.Fatalf("preparing the migrated template database: %v", sharedTemplate.err)
	}

	name := newDatabaseName(tb, "test")

	createDatabase(tb, adminURL, name, sharedTemplate.name)

	return registeredDatabaseURL(tb, adminURL, name)
}

// MigratedPool is MigratedDatabase with a connection pool opened on the new database and closed when the test
// ends, before the database is dropped.
func MigratedPool(tb testing.TB) *pgxpool.Pool {
	tb.Helper()

	databaseURL := MigratedDatabase(tb)

	ctx, cancel := context.WithTimeout(context.Background(), databaseTimeout)
	defer cancel()

	pool, err := store.Open(ctx, databaseURL, pooledConnections)
	if err != nil {
		tb.Fatalf("opening the test database: %v", err)
	}

	tb.Cleanup(pool.Close)

	return pool
}

func templateName() string {
	return templatePrefix + store.MigrationsFingerprint()
}

// ensureTemplate makes sure the migrated template database name exists. It is safe to call concurrently, from
// several connections or several processes: they take turns under an advisory lock, the first builds the
// template and the others find it ready.
func ensureTemplate(ctx context.Context, adminURL, name string) error {
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		return fmt.Errorf("connecting to the test database server: %w", err)
	}
	defer admin.Close(ctx)

	// The lock belongs to the session, so closing the connection releases it even if the build fails.
	if _, err = admin.Exec(ctx, "SELECT pg_advisory_lock($1)", int64(templateLockKey)); err != nil {
		return fmt.Errorf("taking the template lock: %w", err)
	}

	err = dropAbandoned(ctx, admin, time.Now().Add(-abandonedAfter))
	if err != nil {
		return err
	}

	var exists bool
	err = admin.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)", name).Scan(&exists)
	if err != nil {
		return fmt.Errorf("looking for the template: %w", err)
	}

	if exists {
		return nil
	}

	return buildTemplate(ctx, admin, adminURL, name)
}

// buildTemplate creates database name, migrates it and publishes it by renaming. The caller holds the template
// lock.
func buildTemplate(ctx context.Context, admin *pgx.Conn, adminURL, name string) error {
	building := name + buildingSuffix

	// A build that crashed earlier leaves its half-migrated database behind; start over.
	if err := dropDatabaseIfExists(ctx, admin, building); err != nil {
		return err
	}

	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{building}.Sanitize()); err != nil {
		return fmt.Errorf("creating the template database: %w", err)
	}

	if err := migrateDatabase(ctx, adminURL, building); err != nil {
		return err
	}

	rename := "ALTER DATABASE " + pgx.Identifier{building}.Sanitize() + " RENAME TO " + pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, rename); err != nil {
		return fmt.Errorf("publishing the template database: %w", err)
	}

	return nil
}

func migrateDatabase(ctx context.Context, adminURL, name string) error {
	target, err := withDatabase(adminURL, name)
	if err != nil {
		return err
	}

	pool, err := store.Open(ctx, target, 2)
	if err != nil {
		return fmt.Errorf("opening the template database: %w", err)
	}
	defer pool.Close()

	if err = store.Migrate(ctx, pool, slog.New(slog.DiscardHandler)); err != nil {
		return fmt.Errorf("migrating the template database: %w", err)
	}

	return nil
}

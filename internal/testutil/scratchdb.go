package testutil

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// TestDatabaseURLEnv names the environment variable holding the URL of a PostgreSQL server on which tests may
// create and drop databases. `task test` sets it (starting the development database when needed); a plain
// `go test` skips the tests that need a database while it is unset.
const TestDatabaseURLEnv = "TONESMITH_TEST_DATABASE_URL"

const databaseTimeout = 30 * time.Second

// ScratchDatabase creates an empty, uniquely named database on the server named by TONESMITH_TEST_DATABASE_URL,
// drops it when the test ends and returns its connection URL. Use it only when the test needs a database without
// the migrations applied; every other test uses MigratedPool or MigratedDatabase. Like theirs, its URL is registered
// with the leak audit.
func ScratchDatabase(tb testing.TB) string {
	tb.Helper()

	adminURL := requireAdminURL(tb)
	name := newDatabaseName(tb, "scratch")

	createDatabase(tb, adminURL, name, "")

	return registeredDatabaseURL(tb, adminURL, name)
}

// requireAdminURL returns the URL of the test database server, or skips the test when it is not configured.
func requireAdminURL(tb testing.TB) string {
	tb.Helper()

	adminURL := os.Getenv(TestDatabaseURLEnv)
	if adminURL == "" {
		tb.Skipf("%s is not set; use `task test`, or run `task db:up` and export it, to run database tests",
			TestDatabaseURLEnv)
	}

	RegisterSecret(tb, adminURL)

	return adminURL
}

// registeredDatabaseURL returns the URL of database name on the server of adminURL, registered with the leak
// audit: it carries the password of the test server, so no log or response may hold it.
func registeredDatabaseURL(tb testing.TB, adminURL, name string) string {
	tb.Helper()

	registered := databaseURL(tb, adminURL, name)
	RegisterSecret(tb, registered)

	return registered
}

// newDatabaseName returns a name for a new test database of the given kind. It holds the time, by which
// [dropAbandoned] tells the databases that a killed test run left behind.
func newDatabaseName(tb testing.TB, kind string) string {
	tb.Helper()

	return fmt.Sprintf("ts_%s_%d_%s", kind, time.Now().Unix(), randomSuffix(tb))
}

// dropAbandoned drops the test databases that were made before the given time and that nobody is connected to. A test
// drops its own when it ends, so these are of runs that were killed.
func dropAbandoned(ctx context.Context, admin *pgx.Conn, before time.Time) error {
	rows, err := admin.Query(ctx, `SELECT datname::text FROM pg_database
		WHERE datname ~ '^ts_(test|scratch)_[0-9]{10}_' AND split_part(datname, '_', 3)::bigint < $1
			AND NOT EXISTS (SELECT 1 FROM pg_stat_activity WHERE pg_stat_activity.datname = pg_database.datname)`,
		before.Unix())
	if err != nil {
		return fmt.Errorf("looking for abandoned test databases: %w", err)
	}

	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return fmt.Errorf("reading the abandoned test databases: %w", err)
	}

	for _, name := range names {
		if err := dropDatabaseIfExists(ctx, admin, name); err != nil {
			return err
		}
	}

	return nil
}

// randomSuffix returns twelve random hex digits for naming a database.
func randomSuffix(tb testing.TB) string {
	tb.Helper()

	suffix := make([]byte, 6)
	if _, err := rand.Read(suffix); err != nil {
		tb.Fatalf("generating a database name: %v", err)
	}

	return hex.EncodeToString(suffix)
}

// databaseURL returns adminURL with its database replaced by name.
func databaseURL(tb testing.TB, adminURL, name string) string {
	tb.Helper()

	rewritten, err := withDatabase(adminURL, name)
	if err != nil {
		tb.Fatal(err)
	}

	return rewritten
}

func withDatabase(adminURL, name string) (string, error) {
	parsed, err := url.Parse(adminURL)
	if err != nil {
		// The URL is not repeated: it contains the password.
		return "", fmt.Errorf("%s is not a valid URL", TestDatabaseURLEnv)
	}

	parsed.Path = "/" + name

	return parsed.String(), nil
}

// createDatabase creates database name, from the template database when template is not empty, and drops it
// again when the test ends.
func createDatabase(tb testing.TB, adminURL, name, template string) {
	tb.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), databaseTimeout)
	defer cancel()

	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		tb.Fatalf("connecting to the test database server: %v", err)
	}
	defer admin.Close(ctx)

	statement := "CREATE DATABASE " + pgx.Identifier{name}.Sanitize()
	if template != "" {
		// The server copies the files of the template instead of writing each of its pages to the log, which for the
		// tests of one package came to gigabytes.
		statement += " TEMPLATE " + pgx.Identifier{template}.Sanitize() + " STRATEGY FILE_COPY"
	}

	if _, err = admin.Exec(ctx, statement); err != nil {
		tb.Fatalf("creating test database: %v", err)
	}

	tb.Cleanup(func() { dropDatabase(tb, adminURL, name) })
}

func dropDatabase(tb testing.TB, adminURL, name string) {
	tb.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), databaseTimeout)
	defer cancel()

	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		tb.Errorf("connecting to drop test database %s: %v", name, err)

		return
	}
	defer admin.Close(ctx)

	if err = dropDatabaseIfExists(ctx, admin, name); err != nil {
		tb.Errorf("%v", err)
	}
}

func dropDatabaseIfExists(ctx context.Context, admin *pgx.Conn, name string) error {
	_, err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
	if err != nil {
		return fmt.Errorf("dropping test database %s: %w", name, err)
	}

	return nil
}

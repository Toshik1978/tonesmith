package testutil

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Toshik1978/tonesmith/internal/store"
)

// The cached template database is keyed by the migrations' fingerprint, so a migration that changes in place never
// meets a stale template.
func TestTemplateNameCarriesTheMigrationFingerprint(t *testing.T) {
	t.Parallel()

	fingerprint := store.MigrationsFingerprint()
	if fingerprint == "" {
		t.Fatal("the migration fingerprint is empty")
	}

	if name := templateName(); !strings.Contains(name, fingerprint) {
		t.Errorf("template name %q does not contain the fingerprint %q", name, fingerprint)
	}
}

// The URL of a test database names its password, so every test that uses one registers it with the leak audit.
func TestTestDatabasesAreRegisteredSecrets(t *testing.T) {
	t.Parallel()

	for name, databaseURL := range map[string]string{
		"migrated": MigratedDatabase(t),
		"scratch":  ScratchDatabase(t),
	} {
		if !sharedAudit.registered(databaseURL) {
			t.Errorf("the %s database URL is not registered", name)
		}
	}
}

// A run that is killed drops none of its databases, so a later one does, and touches no other database.
func TestAbandonedTestDatabasesAreDropped(t *testing.T) {
	t.Parallel()

	admin, err := pgx.Connect(t.Context(), requireAdminURL(t))
	if err != nil {
		t.Fatalf("connecting: %v", err)
	}
	defer admin.Close(t.Context())

	// Other test binaries drop what is abandoned under this lock when they start, also what this test makes.
	if _, err := admin.Exec(t.Context(), "SELECT pg_advisory_lock($1)", int64(templateLockKey)); err != nil {
		t.Fatalf("taking the template lock: %v", err)
	}

	// Far in the past, so that no other database is older than the limit of the test.
	limit := time.Unix(1_100_000_000, 0)
	suffix := randomSuffix(t)
	names := map[string]bool{
		fmt.Sprintf("ts_test_%d_%s", limit.Unix()-1, suffix):    false,
		fmt.Sprintf("ts_scratch_%d_%s", limit.Unix()-1, suffix): false,
		fmt.Sprintf("ts_test_%d_%s", limit.Unix(), suffix):      true,
		fmt.Sprintf("other_test_%d_%s", limit.Unix()-1, suffix): true,
	}

	for name := range names {
		createDatabase(t, requireAdminURL(t), name, "")
	}

	if err := dropAbandoned(t.Context(), admin, limit); err != nil {
		t.Fatalf("dropAbandoned: %v", err)
	}

	for name, want := range names {
		var kept bool

		err := admin.QueryRow(t.Context(), "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)", name).
			Scan(&kept)
		if err != nil || kept != want {
			t.Errorf("%s is kept = %v, %v; want %v", name, kept, err, want)
		}
	}
}

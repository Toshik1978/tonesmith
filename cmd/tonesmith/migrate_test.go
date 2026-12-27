package main

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/buildinfo"
	"github.com/Toshik1978/tonesmith/internal/config"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

const unreachableDatabaseURL = "postgres://tonesmith:hunter2secret@127.0.0.1:1/tonesmith?sslmode=disable&connect_timeout=2"

// migrateEnv returns a valid configuration pointing at databaseURL. Its secrets, the database URL and the
// encryption key, are registered with the leak audit.
func migrateEnv(t *testing.T, databaseURL string) map[string]string {
	t.Helper()

	if databaseURL != "" {
		testutil.RegisterSecret(t, databaseURL)
	}

	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, config.EncryptionKeyLength))
	testutil.RegisterSecret(t, key)

	return map[string]string{
		"TONESMITH_DATABASE_URL":    databaseURL,
		"TONESMITH_PUBLIC_URL":      "https://tonesmith.example.com",
		"TONESMITH_ENCRYPTION_KEYS": "k1:" + key,
		"TONESMITH_ADMIN_EMAILS":    "admin@example.com",
	}
}

// executeMigrate runs the migrate subcommand with the variables of env set in the process.
func executeMigrate(t *testing.T, env map[string]string, args ...string) (int, string, string) {
	t.Helper()

	setenv(t, env)

	return execute(t, buildinfo.Info{}, append([]string{"migrate"}, args...)...)
}

func TestMigrateAppliesMigrationsAndLogsJSON(t *testing.T) {
	env := migrateEnv(t, testutil.ScratchDatabase(t))

	code, stdout, stderr := executeMigrate(t, env)
	if code != exitOK {
		t.Fatalf("exit code = %d, want 0 (stderr %q)", code, stderr)
	}

	if !strings.Contains(stdout, `"msg":"migration applied"`) || !strings.Contains(stdout, "00001_baseline.sql") {
		t.Errorf("stdout does not report the applied migration: %q", stdout)
	}

	if stderr != "" {
		t.Errorf("stderr = %q, want empty", stderr)
	}

	code, stdout, stderr = executeMigrate(t, env)
	if code != exitOK {
		t.Fatalf("second run: exit code = %d, want 0 (stderr %q)", code, stderr)
	}

	if !strings.Contains(stdout, "up to date") {
		t.Errorf("second run does not report an up-to-date schema: %q", stdout)
	}
}

// Both commands that migrate refuse a database that a newer version has already migrated.
func TestASchemaOfANewerVersionIsRefusedWithExitCode1(t *testing.T) {
	env := migrateEnv(t, testutil.MigratedDatabase(t))

	pool, err := store.Open(t.Context(), env["TONESMITH_DATABASE_URL"], 1)
	if err != nil {
		t.Fatalf("opening the database: %v", err)
	}
	defer pool.Close()

	_, err = pool.Exec(t.Context(),
		"INSERT INTO goose_db_version (version_id, is_applied) VALUES (4711, true)")
	if err != nil {
		t.Fatalf("recording a newer migration: %v", err)
	}

	for _, command := range []string{"migrate", "serve"} {
		setenv(t, env)

		code, _, stderr := execute(t, buildinfo.Info{}, command)
		if code != exitFailure || !strings.Contains(stderr, "newer version") || !strings.Contains(stderr, "4711") {
			t.Errorf("%s: got (%d, %q), want exit code 1 and the version of the schema", command, code, stderr)
		}
	}
}

func TestMigrateReportsEveryConfigurationProblemWithExitCode2(t *testing.T) {
	code, stdout, stderr := executeMigrate(t, noSettings())

	if code != exitUsage {
		t.Errorf("exit code = %d, want 2", code)
	}

	for _, name := range []string{"DATABASE_URL", "PUBLIC_URL", "ENCRYPTION_KEYS", "ADMIN_EMAILS"} {
		if !strings.Contains(stderr, name) {
			t.Errorf("stderr does not mention %s: %q", name, stderr)
		}
	}

	if stdout != "" {
		t.Errorf("stdout = %q, want empty", stdout)
	}
}

func TestMigrateFailsWithExitCode1WhenTheDatabaseIsUnreachable(t *testing.T) {
	code, stdout, stderr := executeMigrate(t, migrateEnv(t, unreachableDatabaseURL))

	if code != exitFailure {
		t.Errorf("exit code = %d, want 1", code)
	}

	if !strings.Contains(stderr, "connecting to the database") {
		t.Errorf("stderr does not explain the failure: %q", stderr)
	}

	if strings.Contains(stdout+stderr, "hunter2secret") {
		t.Errorf("output leaks the database password: %q %q", stdout, stderr)
	}
}

func TestMigrateRejectsUnexpectedArguments(t *testing.T) {
	t.Parallel()

	code, _, stderr := executeMigrate(t, nil, "extra")

	if code != exitUsage {
		t.Errorf("exit code = %d, want 2", code)
	}

	if !strings.Contains(stderr, "extra") {
		t.Errorf("stderr does not mention the argument: %q", stderr)
	}
}

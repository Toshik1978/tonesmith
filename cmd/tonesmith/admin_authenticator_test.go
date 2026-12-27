package main

import (
	"context"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// memberWithSession stores the account of member@example.com with a session, and returns the variables of its database.
func memberWithSession(t *testing.T) map[string]string {
	t.Helper()

	env := migrateEnv(t, testutil.MigratedDatabase(t))
	createAccount(t, env, "member@example.com")
	execOn(t, env, `INSERT INTO sessions (id, user_id, token_hash, created_at, authenticated_at, last_used_at,
		idle_expires_at, absolute_expires_at) SELECT gen_random_uuid(), id, decode(repeat('01', 32), 'hex'), now(),
		now(), now(), now() + interval '1 day', now() + interval '1 day' FROM users`)

	return env
}

func execOn(t *testing.T, env map[string]string, statement string) {
	t.Helper()

	if _, err := openPool(t, env).Exec(context.Background(), statement); err != nil {
		t.Fatalf("running %q: %v", statement, err)
	}
}

func rowsOf(t *testing.T, env map[string]string, table string) int {
	t.Helper()

	var n int

	err := openPool(t, env).QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}

	return n
}

func TestAdminRemoveAuthenticatorRemovesTheAppAndEndsTheSessions(t *testing.T) {
	env := memberWithSession(t)
	execOn(t, env, `INSERT INTO authenticators (user_id, created_at, confirmed_at) SELECT id, now(), now() FROM users`)
	execOn(t, env, `INSERT INTO recovery_codes (user_id, code_hash)
		SELECT id, decode(repeat('02', 32), 'hex') FROM users`)

	code, stdout, stderr := executeAdmin(t, env, "remove-authenticator", "--email", "Member@Example.com")
	if code != exitOK || stdout != "authenticator app removed\n" {
		t.Fatalf("exit code = %d, stdout = %q, stderr = %q, want 0 and the confirmation", code, stdout, stderr)
	}

	for _, table := range []string{"authenticators", "recovery_codes", "sessions"} {
		if n := rowsOf(t, env, table); n != 0 {
			t.Errorf("%d rows left in %s", n, table)
		}
	}

	requireOneEventWithoutActor(t, env, "authenticator_removed")
}

func TestAdminRemoveAuthenticatorOfAnAccountWithoutOneSaysSo(t *testing.T) {
	env := memberWithSession(t)

	code, stdout, stderr := executeAdmin(t, env, "remove-authenticator", "--email", "member@example.com")
	if code != exitOK || stdout != "the account has no authenticator app\n" {
		t.Errorf("exit code = %d, stdout = %q, stderr = %q, want 0 and that there is none", code, stdout, stderr)
	}

	if sessions, events := rowsOf(t, env, "sessions"), rowsOf(t, env, "security_events"); sessions != 1 || events != 0 {
		t.Errorf("%d sessions and %d events, want 1 and none", sessions, events)
	}
}

func TestAdminRemoveAuthenticatorFailsWithExitCode1(t *testing.T) {
	for name, tc := range map[string]struct {
		database func(testing.TB) string
		says     string
	}{
		"without an account":  {testutil.MigratedDatabase, "there is no account with this email"},
		"without a migration": {testutil.ScratchDatabase, "tonesmith migrate"},
	} {
		t.Run(name, func(t *testing.T) {
			env := migrateEnv(t, tc.database(t))

			code, stdout, stderr := executeAdmin(t, env, "remove-authenticator", "--email", "nobody@example.com")
			if code != exitFailure || stdout != "" || !strings.Contains(stderr, tc.says) {
				t.Errorf(
					"exit code = %d, stdout = %q, stderr = %q, want 1, nothing and %q",
					code,
					stdout,
					stderr,
					tc.says,
				)
			}
		})
	}
}

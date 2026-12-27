package main

// The tests in this file prove the operator's way back to password sign-in (001/FR-035).

import (
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

func TestAdminEnablePasswordSignIn(t *testing.T) {
	env := migrateEnv(t, testutil.MigratedDatabase(t))
	pool := openPool(t, env)
	testutil.SetPasswordSignIn(t, pool, false)

	code, stdout, stderr := executeAdmin(t, env, "enable-password-sign-in")
	if code != exitOK || stdout != "password sign-in is now on\n" {
		t.Fatalf("got (%d, %q, %q), want it turned on", code, stdout, stderr)
	}

	if !strings.Contains(stderr, "password sign-in turned on") {
		t.Errorf("stderr = %q, want the log record", stderr)
	}

	if on, err := settings.PasswordSignIn(t.Context(), pool); err != nil || !on {
		t.Errorf("PasswordSignIn = %v, %v; want true", on, err)
	}

	requireOneEventWithoutActor(t, env, "instance_setting_changed")

	// Once it is on, the command changes and records nothing.
	code, stdout, stderr = executeAdmin(t, env, "enable-password-sign-in")
	if code != exitOK || stdout != "password sign-in is already on\n" {
		t.Errorf("got (%d, %q, %q), want nothing to do", code, stdout, stderr)
	}

	requireOneEventWithoutActor(t, env, "instance_setting_changed")
}

// The keys are read to check the configuration and no more: the command stores no secret, so it works with keys that
// are not the ones of the stored secrets.
func TestAdminEnablePasswordSignInNeedsNoStoredKey(t *testing.T) {
	env := migrateEnv(t, testutil.MigratedDatabase(t))
	pool := openPool(t, env)
	testutil.SetPasswordSignIn(t, pool, false)

	_, err := pool.Exec(t.Context(), `INSERT INTO settings (scope, key, ciphertext, key_id, updated_at)
		VALUES ('instance', 'oidc.other', '\x00', 'gone', now())`)
	if err != nil {
		t.Fatalf("storing a secret of another key: %v", err)
	}

	if code, stdout, stderr := executeAdmin(t, env, "enable-password-sign-in"); code != exitOK {
		t.Errorf("got (%d, %q, %q), want success", code, stdout, stderr)
	}
}

func TestAdminEnablePasswordSignInNeedsTheSchema(t *testing.T) {
	env := migrateEnv(t, testutil.ScratchDatabase(t))

	code, stdout, stderr := executeAdmin(t, env, "enable-password-sign-in")
	if code != exitFailure || stdout != "" || !strings.Contains(stderr, "tonesmith migrate") {
		t.Errorf("got (%d, %q, %q), want the hint to migrate", code, stdout, stderr)
	}
}

func TestAdminResetLinkWhilePasswordSignInIsOffSaysHowToTurnItOn(t *testing.T) {
	env := migrateEnv(t, testutil.MigratedDatabase(t))
	createAccount(t, env, "member@example.com")
	testutil.SetPasswordSignIn(t, openPool(t, env), false)

	code, stdout, stderr := executeAdmin(t, env, "reset-link", "--email", "member@example.com")
	if code != exitFailure || stdout != "" || !strings.Contains(stderr, "tonesmith admin enable-password-sign-in") {
		t.Errorf("got (%d, %q, %q), want a failure that names the command", code, stdout, stderr)
	}
}

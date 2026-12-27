package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// createAccount stores an account for email that has no password.
func createAccount(t *testing.T, env map[string]string, email string) {
	t.Helper()

	err := dbq.New(openPool(t, env)).CreateUser(context.Background(), dbq.CreateUserParams{
		ID: uuid.NewV7(), Email: email, DisplayName: "Member", CreatedAt: time.Now(),
	})
	if err != nil {
		t.Fatalf("creating the account: %v", err)
	}
}

func TestAdminResetLinkPrintsAWorkingLinkForAnyAccount(t *testing.T) {
	env := migrateEnv(t, testutil.MigratedDatabase(t))
	env["TONESMITH_LOG_LEVEL"] = "debug"
	createAccount(t, env, "member@example.com")

	code, stdout, stderr := executeAdmin(t, env, "reset-link", "--email", "Member@Example.com")
	if code != exitOK {
		t.Fatalf("exit code = %d, want 0 (stderr %q)", code, stderr)
	}

	token := tokenOf(t, stdout)
	if strings.Contains(stderr, token) || strings.Contains(stderr, "/link#") {
		t.Errorf("the link leaked into the logs: %q", stderr)
	}

	link, err := linksOn(openPool(t, env)).InspectLink(context.Background(), token)
	if err != nil {
		t.Fatalf("the printed link is not open: %v", err)
	}

	if link.Purpose != accounts.PurposeReset || link.Email != "member@example.com" {
		t.Errorf("link = %+v, want a reset link for member@example.com", link)
	}

	if left := time.Until(link.ExpiresAt); left < 23*time.Hour || left > 24*time.Hour {
		t.Errorf("the link expires in %v, want about 24 hours", left)
	}

	requireOneEventWithoutActor(t, env, "reset_link_issued")
}

// requireOneEventWithoutActor checks that the only security event is one of kind that names nobody who acted.
func requireOneEventWithoutActor(t *testing.T, env map[string]string, kind string) {
	t.Helper()

	var matching, all int

	err := openPool(t, env).QueryRow(context.Background(), `SELECT
		count(*) FILTER (WHERE kind = $1 AND actor_user_id IS NULL), count(*)
		FROM security_events`, kind).Scan(&matching, &all)
	if err != nil {
		t.Fatal(err)
	}

	if matching != 1 || all != 1 {
		t.Errorf("%d of %d events are %s without an actor, want 1 of 1", matching, all, kind)
	}
}

func TestAdminResetLinkLastsAsLongAsConfigured(t *testing.T) {
	env := migrateEnv(t, testutil.MigratedDatabase(t))
	env["TONESMITH_RESET_LINK_TTL"] = "1h"
	createAccount(t, env, "member@example.com")

	code, stdout, stderr := executeAdmin(t, env, "reset-link", "--email", "member@example.com")
	if code != exitOK {
		t.Fatalf("exit code = %d, want 0 (stderr %q)", code, stderr)
	}

	link, err := linksOn(openPool(t, env)).InspectLink(context.Background(), tokenOf(t, stdout))
	if err != nil {
		t.Fatalf("the printed link is not open: %v", err)
	}

	if left := time.Until(link.ExpiresAt); left < 59*time.Minute || left > time.Hour {
		t.Errorf("the link expires in %v, want about an hour", left)
	}
}

// The account may be enabled again while the link lasts, so a disabled account gets one that waits for that.
func TestAdminResetLinkOfADisabledAccountWaitsForItToBeEnabled(t *testing.T) {
	env := migrateEnv(t, testutil.MigratedDatabase(t))
	createAccount(t, env, "member@example.com")

	_, err := openPool(t, env).Exec(context.Background(), `UPDATE users SET status = 'disabled'`)
	if err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := executeAdmin(t, env, "reset-link", "--email", "member@example.com")
	if code != exitOK {
		t.Fatalf("exit code = %d, want 0 (stderr %q)", code, stderr)
	}

	_, err = linksOn(openPool(t, env)).InspectLink(context.Background(), tokenOf(t, stdout))
	if !errors.Is(err, accounts.ErrLinkGone) {
		t.Errorf("InspectLink = %v, want ErrLinkGone while the account is disabled", err)
	}
}

func TestAdminResetLinkRefusesAnAddressWithoutAnAccount(t *testing.T) {
	env := migrateEnv(t, testutil.MigratedDatabase(t))

	// A configured administrator is no exception: without an account there is no password to reset.
	code, stdout, stderr := executeAdmin(t, env, "reset-link", "--email", "admin@example.com")
	if code != exitFailure || stdout != "" || !strings.Contains(stderr, "there is no account with this email") {
		t.Errorf("exit code = %d, stdout = %q, stderr = %q, want 1, nothing and the reason", code, stdout, stderr)
	}
}

func TestAdminResetLinkRequiresAMigratedDatabase(t *testing.T) {
	env := migrateEnv(t, testutil.ScratchDatabase(t))

	code, stdout, stderr := executeAdmin(t, env, "reset-link", "--email", "member@example.com")
	if code != exitFailure || stdout != "" || !strings.Contains(stderr, "tonesmith migrate") {
		t.Errorf("exit code = %d, stdout = %q, stderr = %q, want 1, nothing, a hint", code, stdout, stderr)
	}
}

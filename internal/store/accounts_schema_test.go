package store_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file pin the constraints of the account tables (00003_accounts.sql) with plain SQL, so
// they hold whatever the query layer does.

// Constraint names the schema tests expect; a violation is matched by name so a test fails for the intended rule
// and not for an unrelated one.
const (
	usersEmailLowerIndex      = "users_email_lower_key"
	usersStatusCheck          = "users_status_check"
	linksPurposeCheck         = "one_time_links_purpose_check"
	linksTokenHashKey         = "one_time_links_token_hash_key"
	linksTokenHashLengthCheck = "one_time_links_token_hash_check"
	linksTargetCheck          = "one_time_links_target_check"
	linksOpenEmailIndex       = "one_time_links_open_email_key"
	linksOpenUserIndex        = "one_time_links_open_user_key"
	sessionsTokenHashKey      = "sessions_token_hash_key"
	sessionsTokenHashLength   = "sessions_token_hash_check"
)

// schemaNow() is the fixed time the rows of these tests are created at.
func schemaNow() time.Time { return time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC) }

// tokenHash returns a 32-byte value standing in for a SHA-256 digest, different for each seed.
func tokenHash(seed byte) []byte { return bytes.Repeat([]byte{seed}, 32) }

func insertLink(t *testing.T, pool *pgxpool.Pool, purpose string, email *string, userID *uuid.UUID, hash []byte) error {
	t.Helper()

	_, err := pool.Exec(context.Background(), `
		INSERT INTO one_time_links (id, purpose, token_hash, email, user_id, created_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		uuid.NewV7(), purpose, hash, email, userID, schemaNow(), schemaNow().Add(24*time.Hour))
	if err != nil {
		return fmt.Errorf("inserting a %s link: %w", purpose, err)
	}

	return nil
}

// requireViolation fails the test unless err is a PostgreSQL error with the given SQLSTATE class and constraint.
func requireViolation(t *testing.T, err error, code, constraint string) {
	t.Helper()

	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Fatalf("error = %v, want a PostgreSQL %s violation of %s", err, code, constraint)
	}

	if pgErr.Code != code || pgErr.ConstraintName != constraint {
		t.Fatalf("violation = %s on %q (%s), want %s on %q", pgErr.Code, pgErr.ConstraintName, pgErr.Message, code,
			constraint)
	}
}

func count(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()

	var n int
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}

	return n
}

const (
	uniqueViolation  = "23505"
	checkViolation   = "23514"
	notNullViolation = "23502"
	foreignKeyError  = "23503"
)

// 001/FR-006: an address belongs to one account, however it is spelled.
func TestUsersEmailIsUniqueIgnoringCase(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	insertUser(t, pool, "Ada@Example.com", schemaNow())

	_, err := pool.Exec(
		context.Background(),
		`INSERT INTO users (id, email, display_name, status, created_at) VALUES ($1, 'ada@example.COM', 'Other', 'active', $2)`,
		uuid.NewV7(),
		schemaNow(),
	)
	requireViolation(t, err, uniqueViolation, usersEmailLowerIndex)
}

func TestUsersRejectInvalidValues(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)

	tests := map[string]struct {
		email, displayName, status string
		constraint                 string
	}{
		"unknown status": {"a@example.com", "Ada", "pending", usersStatusCheck},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := pool.Exec(context.Background(),
				`INSERT INTO users (id, email, display_name, status, created_at) VALUES ($1, $2, $3, $4, $5)`,
				uuid.NewV7(), tc.email, tc.displayName, tc.status, schemaNow())
			requireViolation(t, err, checkViolation, tc.constraint)
		})
	}
}

func TestUsersAcceptEveryStatus(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)

	for name, tc := range map[string]struct{ email, displayName, status string }{
		"active":   {"a@example.com", "Ada", "active"},
		"disabled": {"b@example.com", "Ada", "disabled"},
	} {
		_, err := pool.Exec(context.Background(),
			`INSERT INTO users (id, email, display_name, status, created_at) VALUES ($1, $2, $3, $4, $5)`,
			uuid.NewV7(), tc.email, tc.displayName, tc.status, schemaNow())
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPasswordCredentialIsOnePerUserAndGoesWithTheUser(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	ctx := context.Background()
	userID := insertUser(t, pool, "ada@example.com", schemaNow())

	insert := `INSERT INTO password_credentials (user_id, hash, updated_at) VALUES ($1, '$argon2id$stub', $2)`

	if _, err := pool.Exec(ctx, insert, userID, schemaNow()); err != nil {
		t.Fatalf("inserting the credential: %v", err)
	}

	_, err := pool.Exec(ctx, insert, userID, schemaNow())
	requireViolation(t, err, uniqueViolation, "password_credentials_pkey")

	_, err = pool.Exec(ctx, insert, uuid.New(), schemaNow())
	requireViolation(t, err, foreignKeyError, "password_credentials_user_id_fkey")

	if _, err = pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, userID); err != nil {
		t.Fatalf("deleting the user: %v", err)
	}

	if n := count(t, pool, `SELECT count(*) FROM password_credentials`); n != 0 {
		t.Errorf("%d credentials remain after the user was deleted, want 0", n)
	}
}

func TestOneTimeLinkRejectsInvalidValues(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	userID := insertUser(t, pool, "ada@example.com", schemaNow())

	tests := map[string]struct {
		purpose    string
		email      *string
		userID     *uuid.UUID
		hash       []byte
		code       string
		constraint string
	}{
		"unknown purpose":      {"login", new("a@example.com"), nil, tokenHash(1), checkViolation, linksPurposeCheck},
		"setup without email":  {"setup", nil, nil, tokenHash(1), checkViolation, linksTargetCheck},
		"invite without email": {"invite", nil, &userID, tokenHash(1), checkViolation, linksTargetCheck},
		"reset without user":   {"reset", nil, nil, tokenHash(1), checkViolation, linksTargetCheck},
		"setup with a user": {
			"setup",
			new("a@example.com"),
			&userID,
			tokenHash(1),
			checkViolation,
			linksTargetCheck,
		},
		"invite with a user": {
			"invite",
			new("a@example.com"),
			&userID,
			tokenHash(1),
			checkViolation,
			linksTargetCheck,
		},
		"reset with an email": {
			"reset",
			new("a@example.com"),
			&userID,
			tokenHash(1),
			checkViolation,
			linksTargetCheck,
		},
		"token hash too short": {
			"setup",
			new("a@example.com"),
			nil,
			[]byte{1, 2, 3},
			checkViolation,
			linksTokenHashLengthCheck,
		},
		"reset for unknown user": {
			"reset",
			nil,
			new(uuid.New()),
			tokenHash(1),
			foreignKeyError,
			"one_time_links_user_id_fkey",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			requireViolation(t, insertLink(t, pool, tc.purpose, tc.email, tc.userID, tc.hash), tc.code, tc.constraint)
		})
	}
}

func TestOneTimeLinkTokenHashIsUnique(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)

	if err := insertLink(t, pool, "setup", new("a@example.com"), nil, tokenHash(7)); err != nil {
		t.Fatalf("first link: %v", err)
	}

	err := insertLink(t, pool, "invite", new("b@example.com"), nil, tokenHash(7))
	requireViolation(t, err, uniqueViolation, linksTokenHashKey)
}

func TestOneTimeLinkAllowsOneOpenLinkPerPurposeAndTarget(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	ctx := context.Background()
	userID := insertUser(t, pool, "ada@example.com", schemaNow())

	if err := insertLink(t, pool, "invite", new("New@Example.com"), nil, tokenHash(1)); err != nil {
		t.Fatalf("first invite: %v", err)
	}

	// The same address in another case, for the same purpose, is the same target.
	err := insertLink(t, pool, "invite", new("new@example.com"), nil, tokenHash(2))
	requireViolation(t, err, uniqueViolation, linksOpenEmailIndex)

	// Another purpose for the same address is a different link.
	if err = insertLink(t, pool, "setup", new("new@example.com"), nil, tokenHash(3)); err != nil {
		t.Errorf("setup link for the same address: %v", err)
	}

	if err = insertLink(t, pool, "reset", nil, &userID, tokenHash(4)); err != nil {
		t.Fatalf("first reset: %v", err)
	}

	err = insertLink(t, pool, "reset", nil, &userID, tokenHash(5))
	requireViolation(t, err, uniqueViolation, linksOpenUserIndex)

	// A used or a revoked link is no longer open, so a new one can be issued.
	_, err = pool.Exec(ctx, `UPDATE one_time_links SET used_at = $1 WHERE purpose = 'reset'`, schemaNow())
	requireNoError(t, "marking the reset used", err)

	if err = insertLink(t, pool, "reset", nil, &userID, tokenHash(5)); err != nil {
		t.Errorf("reset after the previous was used: %v", err)
	}

	_, err = pool.Exec(ctx, `UPDATE one_time_links SET revoked_at = $1 WHERE purpose = 'invite'`, schemaNow())
	requireNoError(t, "revoking the invite", err)

	if err = insertLink(t, pool, "invite", new("new@example.com"), nil, tokenHash(6)); err != nil {
		t.Errorf("invite after the previous was revoked: %v", err)
	}
}

func TestOneTimeLinkReferencesUsers(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	ctx := context.Background()
	target := insertUser(t, pool, "target@example.com", schemaNow())
	issuer := insertUser(t, pool, "issuer@example.com", schemaNow())

	_, err := pool.Exec(ctx, `
		INSERT INTO one_time_links (id, purpose, token_hash, user_id, issued_by, created_at, expires_at)
		VALUES ($1, 'reset', $2, $3, $4, $5, $5)`,
		uuid.NewV7(), tokenHash(1), target, issuer, schemaNow())
	if err != nil {
		t.Fatalf("inserting the reset link: %v", err)
	}

	_, err = pool.Exec(ctx, `
		INSERT INTO one_time_links (id, purpose, token_hash, email, issued_by, created_at, expires_at)
		VALUES ($1, 'invite', $2, 'x@example.com', $3, $4, $4)`,
		uuid.NewV7(), tokenHash(2), uuid.New(), schemaNow())
	requireViolation(t, err, foreignKeyError, "one_time_links_issued_by_fkey")

	// The issuer leaves: the link goes with them, as whoever kept it must not get in with it.
	if _, err = pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, issuer); err != nil {
		t.Fatalf("deleting the issuer: %v", err)
	}

	if n := count(t, pool, `SELECT count(*) FROM one_time_links`); n != 0 {
		t.Errorf("%d links are left after the issuer was deleted, want none", n)
	}

	_, err = pool.Exec(ctx, `
		INSERT INTO one_time_links (id, purpose, token_hash, user_id, created_at, expires_at)
		VALUES ($1, 'reset', $2, $3, $4, $4)`, uuid.NewV7(), tokenHash(3), target, schemaNow())
	if err != nil {
		t.Fatalf("inserting a reset link of the operator: %v", err)
	}

	// The target leaves: its reset link goes with it.
	if _, err = pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, target); err != nil {
		t.Fatalf("deleting the target: %v", err)
	}

	if n := count(t, pool, `SELECT count(*) FROM one_time_links`); n != 0 {
		t.Errorf("%d links remain after the target user was deleted, want 0", n)
	}
}

func TestSessionsAcceptAndRefuse(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	userID := insertUser(t, pool, "ada@example.com", schemaNow())

	mustInsert(t, pool, "sessions", sessionRow(userID, 1))

	seed := byte(1)
	fresh := func() row { seed++; return sessionRow(userID, seed) }

	requireRefused(t, pool, "sessions", fresh, map[string]violation{
		"a token that is issued": {row{"token_hash": tokenHash(1)}, uniqueViolation, sessionsTokenHashKey},
		"a hash of 1 byte":       check(sessionsTokenHashLength, row{"token_hash": []byte{1}}),
		"user that is not there": {row{"user_id": uuid.New()}, foreignKeyError, "sessions_user_id_fkey"},
	})
}

func TestSessionsGoWithTheirUser(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	userID := insertUser(t, pool, "ada@example.com", schemaNow())
	storedSession(t, pool, userID, 1)

	if _, err := pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, userID); err != nil {
		t.Fatalf("deleting the user: %v", err)
	}

	if n := count(t, pool, `SELECT count(*) FROM sessions`); n != 0 {
		t.Errorf("%d sessions remain after the user was deleted, want 0", n)
	}
}

func TestSecurityEventsKeepTheirRowWhenAUserIsDeleted(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	ctx := context.Background()
	actor := insertUser(t, pool, "admin@example.com", schemaNow())
	target := insertUser(t, pool, "member@example.com", schemaNow())

	eventID := uuid.NewV7()

	_, err := pool.Exec(ctx, `
		INSERT INTO security_events (id, occurred_at, kind, actor_user_id, target_user_id, target_email)
		VALUES ($1, $2, 'user_deleted', $3, $4, 'member@example.com')`, eventID, schemaNow(), actor, target)
	if err != nil {
		t.Fatalf("recording the event: %v", err)
	}

	for _, id := range []uuid.UUID{actor, target} {
		if _, err = pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, id); err != nil {
			t.Fatalf("deleting user %v: %v", id, err)
		}
	}

	var gotActor, gotTarget *uuid.UUID

	err = pool.QueryRow(ctx, `SELECT actor_user_id, target_user_id FROM security_events WHERE id = $1`, eventID).
		Scan(&gotActor, &gotTarget)
	if err != nil {
		t.Fatalf("reading the event after the users were deleted: %v", err)
	}

	if gotActor == nil || *gotActor != actor || gotTarget == nil || *gotTarget != target {
		t.Errorf("the event names (%v, %v), want the deleted users %v and %v", gotActor, gotTarget, actor, target)
	}
}

// The kinds are what the list of events is read by, so a misspelled one must not be stored.
func TestSecurityEventsAcceptOnlyKnownKinds(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	event := func(kind string) row {
		return row{"id": uuid.NewV7(), "occurred_at": schemaNow(), "kind": kind}
	}

	for _, kind := range []string{
		"sign_in_succeeded", "sign_in_failed", "signed_out", "sessions_ended", "invite_issued", "invite_revoked",
		"invite_used", "setup_link_issued", "reset_link_issued", "reset_link_revoked", "password_changed",
		"password_removed", "display_name_changed", "user_disabled", "user_enabled", "user_deleted", "account_deleted", "identity_linked",
		"identity_unlinked", "instance_setting_changed", "provider_changed", "data_exported", "authenticator_added",
		"authenticator_removed", "recovery_codes_created", "recovery_code_used", "passkey_added", "passkey_removed",
		"library_connected", "library_shared", "library_unshared", "library_disconnected",
		"library_adding_allowed", "library_adding_ended",
	} {
		if err := insertRow(pool, "security_events", event(kind)); err != nil {
			t.Errorf("kind %q: %v", kind, err)
		}
	}

	requireViolation(t, insertRow(pool, "security_events", event("signed_in")), checkViolation,
		"security_events_kind_check")
}

// A refusal is recorded once per subject, and a key has one canary.
func TestRecordedRefusalsAndKeyChecksAreOnePerKey(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	refusal := row{"subject": "ip:198.51.100.9", "period_ends_at": schemaNow()}
	keyCheck := row{"key_id": "k1", "canary": []byte("sealed"), "created_at": schemaNow()}

	mustInsert(t, pool, "recorded_refusals", refusal)
	mustInsert(t, pool, "key_checks", keyCheck)

	requireViolation(t, insertRow(pool, "recorded_refusals", refusal), uniqueViolation, "recorded_refusals_pkey")
	requireViolation(t, insertRow(pool, "key_checks", keyCheck), uniqueViolation, "key_checks_pkey")
}

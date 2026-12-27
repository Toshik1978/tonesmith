package accounts_test

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove the deletion of one's own account: confirmed by typing, by the password or else a
// recent sign-in, everything the person owns gone, and the last administrator kept (001/FR-052, 001/FR-041).

// wrongPassword is not the password of any account in these tests.
const wrongPassword = "not the password at all"

// userAccount returns what signed-in users do to their own account, on the fixture's database and clock.
func (f *fixture) userAccount() *auth.Account {
	return auth.NewAccount(auth.AccountConfig{
		DB:       store.NewDB(f.pool),
		Hasher:   f.hasher,
		Policy:   f.policy,
		Throttle: auth.NewThrottle(store.NewDB(f.pool), f.clock, nil),
		Clock:    f.clock,
	})
}

// session creates a session for userID and returns it with its token.
func (f *fixture) session(t *testing.T, userID uuid.UUID) (auth.Session, string) {
	t.Helper()

	session, token, err := f.sessions.Create(context.Background(), userID, auth.ClientInfo{})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	testutil.RegisterSecret(t, token)

	return session, token
}

// deleteOwnWith asks, from session of userID, to delete the account with the confirmation text and password given.
func (f *fixture) deleteOwnWith(userID, session uuid.UUID, confirmation, password string) error {
	deletion := accounts.NewAccountDeletion(accounts.AccountDeletionConfig{
		DB:      store.NewDB(f.pool),
		Admins:  accounts.NewAdmins([]string{adminEmail, opsEmail}),
		Account: f.userAccount(),
		Clock:   f.clock,
	})

	return deletion.Delete( //nolint:wrapcheck // compared with the sentinels
		context.Background(), accounts.DeleteAccountInput{
			UserID: userID, SessionID: session, Confirmation: confirmation, Password: password,
			Client: issuerClient(),
		},
	)
}

// deleteOwn is deleteOwnWith with the right confirmation text.
func (f *fixture) deleteOwn(userID, session uuid.UUID, password string) error {
	return f.deleteOwnWith(userID, session, accounts.DeletionConfirmation, password)
}

// failures returns the failure count of the sign-in throttle of email and of the client of these tests.
func (f *fixture) failures(t *testing.T, email string) (account, source int) {
	t.Helper()

	const query = "SELECT coalesce(sum(failures), 0) FROM auth_throttle WHERE bucket = $1"

	return f.count(t, query, auth.AccountBucket(email)), f.count(t, query, "ip:"+issuerClient().IP.String())
}

// requireNotDeleted fails unless userID still exists and no account_deleted event was recorded.
func (f *fixture) requireNotDeleted(t *testing.T, userID uuid.UUID) {
	t.Helper()

	if n := f.count(t, "SELECT count(*) FROM users WHERE id = $1", userID); n != 1 {
		t.Error("the account is gone")
	}

	if events := f.eventsOfKind(t, "account_deleted"); len(events) != 0 {
		t.Errorf("a refused deletion recorded %+v", events)
	}
}

// ownEverything gives userID a row in every table of what a user owns besides their password and sessions; session is
// the one that started the flows in progress.
func (f *fixture) ownEverything(t *testing.T, userID, session uuid.UUID) {
	t.Helper()

	provider := uuid.NewV7()
	later := issuedAt().Add(10 * time.Minute)

	f.exec(t, "INSERT INTO identity_providers (id, slug, display_name, issuer, client_id, enabled, created_at, "+
		"updated_at) VALUES ($1, 'corp', 'Corp', 'https://id.example.com', 'tonesmith', true, $2, $2)",
		provider, issuedAt())
	f.exec(t, "INSERT INTO external_identities (id, user_id, provider_id, issuer, subject, linked_at) "+
		"VALUES ($1, $2, $3, 'https://id.example.com', 'subject-1', $4)", uuid.NewV7(), userID, provider, issuedAt())
	f.exec(t, "INSERT INTO settings (scope, user_id, key, value, updated_at, updated_by) "+
		"VALUES ('user', $1, 'search.keywords', '\"go\"', $2, $1)", userID, issuedAt())
	f.exec(t, "INSERT INTO oidc_flows (id, provider_id, intent, session_id, nonce, pkce_verifier, expires_at) "+
		"VALUES ($1, $2, 'link', $3, 'nonce', repeat('v', 43), $4)", uuid.NewV7(), provider, session, later)
	f.exec(t, "INSERT INTO authenticators (user_id, created_at, confirmed_at) VALUES ($1, $2, $2)",
		userID, issuedAt())
	f.exec(t, "INSERT INTO recovery_codes (user_id, code_hash) VALUES ($1, decode(repeat('01', 32), 'hex'))", userID)
	f.exec(t, "INSERT INTO started_sign_ins (id, token_hash, user_id, expires_at) "+
		"VALUES ($1, decode(repeat('02', 32), 'hex'), $2, $3)", uuid.NewV7(), userID, later)
	f.exec(t, "INSERT INTO passkeys (id, user_id, credential_id, credential, name, created_at) "+
		"VALUES ($1, $2, '\\x03', '{}', 'Laptop', $3)", uuid.NewV7(), userID, issuedAt())
	f.exec(t, "INSERT INTO passkey_ceremonies (id, intent, session_id, data, expires_at) "+
		"VALUES ($1, 'add', $2, '{}', $3)", uuid.NewV7(), session, later)
}

// The administrator's deletion shares the removal with this one, whose test of the address and the rows it leaves is
// beside that one.
func TestDeletingOnesOwnAccountRemovesEverythingTheUserOwnsAndSignsThemOut(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.issuer(t)
	user := f.member(t, userEmail)
	keeper := f.member(t, "keeper@example.com")
	current, _ := f.session(t, user)
	_, otherToken := f.session(t, user)
	f.session(t, keeper)
	f.ownEverything(t, user, current.ID)

	f.clock.Advance(time.Hour) // the password confirms however long ago the session signed in

	if err := f.deleteOwn(user, current.ID, goodPassword); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	owned := f.count(t, `SELECT
		(SELECT count(*) FROM users WHERE id = $1)
		+ (SELECT count(*) FROM password_credentials WHERE user_id = $1)
		+ (SELECT count(*) FROM sessions WHERE user_id = $1)
		+ (SELECT count(*) FROM external_identities)
		+ (SELECT count(*) FROM settings)
		+ (SELECT count(*) FROM oidc_flows)
		+ (SELECT count(*) FROM authenticators)
		+ (SELECT count(*) FROM recovery_codes)
		+ (SELECT count(*) FROM started_sign_ins)
		+ (SELECT count(*) FROM passkeys)
		+ (SELECT count(*) FROM passkey_ceremonies)`, user)
	if owned != 0 {
		t.Errorf("%d rows of the deleted user remain", owned)
	}

	// Signed in on another device, the user's next request is signed out.
	if _, err := f.sessions.Validate(t.Context(), otherToken); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("Validate(the other session) = %v, want auth.ErrNoSession", err)
	}

	if n := f.sessionsOf(t, keeper); n != 1 {
		t.Errorf("sessions of another user = %d, want 1", n)
	}

	want := storedEvent{
		Kind: "account_deleted", HasActor: true, HasTarget: true, Detail: "{}", OccurredAt: issuedAt().Add(time.Hour),
	}
	if events := f.eventsOfKind(t, "account_deleted"); len(events) != 1 || events[0] != want {
		t.Errorf("account_deleted events = %+v, want only %+v", events, want)
	}

	var ip netip.Addr

	err := f.pool.QueryRow(t.Context(), "SELECT ip FROM security_events WHERE kind = 'account_deleted'").Scan(&ip)
	if err != nil || ip != issuerClient().IP {
		t.Errorf("event address = %v, %v; want %s", ip, err, issuerClient().IP)
	}

	if account, source := f.failures(t, userEmail); account+source != 0 {
		t.Errorf("the right password left %d and %d failures counted, want none", account, source)
	}
}

func TestDeletingOnesOwnAccountRequiresTheConfirmationText(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	user := f.member(t, userEmail)
	current, _ := f.session(t, user)

	for _, confirmation := range []string{"", "delete", " DELETE", "DELETE ", "yes"} {
		err := f.deleteOwnWith(user, current.ID, confirmation, wrongPassword)
		if !errors.Is(err, accounts.ErrDeletionNotConfirmed) {
			t.Errorf("Delete(confirmation %q) = %v, want ErrDeletionNotConfirmed", confirmation, err)
		}
	}

	f.requireNotDeleted(t, user)

	// The password is not looked at without the confirmation, so nothing is counted or recorded.
	if account, _ := f.failures(t, userEmail); account != 0 || len(f.events(t)) != 0 {
		t.Errorf("unconfirmed deletions counted %d failures and recorded %+v", account, f.events(t))
	}
}

func TestDeletingOnesOwnAccountRequiresThePasswordOfAUserWhoHasOne(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	user := f.member(t, userEmail)
	current, _ := f.session(t, user) // signed in just now: a recent sign-in does not stand in for the password

	err := f.deleteOwn(user, current.ID, "")
	if !errors.Is(err, auth.ErrCurrentPasswordRequired) {
		t.Fatalf("Delete without the password = %v, want auth.ErrCurrentPasswordRequired", err)
	}

	f.requireNotDeleted(t, user)

	if account, _ := f.failures(t, userEmail); account != 0 {
		t.Errorf("a missing password counted %d failures, want none", account)
	}
}

func TestDeletingOnesOwnAccountThrottlesWrongPasswordsLikeSignIn(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	testutil.RegisterSecret(t, wrongPassword)

	user := f.member(t, userEmail)
	current, _ := f.session(t, user)

	for i := range 5 {
		if err := f.deleteOwn(user, current.ID, wrongPassword); !errors.Is(err, auth.ErrWrongCurrentPassword) {
			t.Fatalf("attempt %d: Delete = %v, want auth.ErrWrongCurrentPassword", i+1, err)
		}
	}

	f.requireNotDeleted(t, user)

	if account, source := f.failures(t, userEmail); account != 5 || source != 5 {
		t.Errorf("failures of the account and the source = %d and %d, want 5 each", account, source)
	}

	if n := len(f.eventsOfKind(t, "sign_in_failed")); n != 5 {
		t.Errorf("%d sign_in_failed events, want 5", n)
	}

	// The fifth blocked the account: even the right password is not checked until the block ends.
	var throttled *auth.ThrottledError
	if err := f.deleteOwn(user, current.ID, goodPassword); !errors.As(err, &throttled) {
		t.Fatalf("Delete while blocked = %v, want an *auth.ThrottledError", err)
	}

	f.requireNotDeleted(t, user)
	f.clock.Advance(time.Minute)

	if err := f.deleteOwn(user, current.ID, goodPassword); err != nil {
		t.Fatalf("Delete after the block: %v", err)
	}
}

func TestDeletingAnAccountWithoutAPasswordRequiresARecentSignIn(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	user := f.createUser(t, userEmail)
	stale, _ := f.session(t, user)

	f.clock.Advance(auth.ReconfirmationWindow + time.Second)

	if err := f.deleteOwn(user, stale.ID, ""); !errors.Is(err, auth.ErrReconfirmationRequired) {
		t.Fatalf("Delete long after the sign-in = %v, want auth.ErrReconfirmationRequired", err)
	}

	f.requireNotDeleted(t, user)

	// A sign-in exactly as long ago as the window is still recent.
	recent, _ := f.session(t, user)
	f.clock.Advance(auth.ReconfirmationWindow)

	if err := f.deleteOwn(user, recent.ID, ""); err != nil {
		t.Fatalf("Delete within the window: %v", err)
	}

	if n := f.userCount(t); n != 0 {
		t.Errorf("%d users, want none", n)
	}
}

func TestDeletingOnesOwnAccountFromAnEndedOrForeignSessionChangesNothing(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	withPassword := f.member(t, userEmail)
	without := f.createUser(t, inviteeEmail)

	for user, password := range map[uuid.UUID]string{withPassword: goodPassword, without: ""} {
		ended, _ := f.session(t, user)
		if err := f.sessions.Delete(t.Context(), user, ended.ID); err != nil {
			t.Fatalf("Sessions.Delete: %v", err)
		}

		if err := f.deleteOwn(user, ended.ID, password); !errors.Is(err, auth.ErrNoSession) {
			t.Errorf("Delete from an ended session = %v, want auth.ErrNoSession", err)
		}

		f.requireNotDeleted(t, user)
	}

	foreign, _ := f.session(t, without)

	if err := f.deleteOwn(withPassword, foreign.ID, goodPassword); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("Delete from another user's session = %v, want auth.ErrNoSession", err)
	}

	f.requireNotDeleted(t, withPassword)
}

func TestTheOnlyActiveAdministratorCannotDeleteTheirOwnAccount(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.member(t, adminEmail)
	current, _ := f.session(t, admin)
	// Neither an ordinary user nor a disabled administrator counts.
	f.createUser(t, userEmail)
	ops := f.createUser(t, opsEmail)
	f.exec(t, "UPDATE users SET status = 'disabled' WHERE id = $1", ops)

	requireLastAdministrator(t, "Delete", f.deleteOwn(admin, current.ID, goodPassword))
	f.requireNotDeleted(t, admin)

	if n := f.sessionsOf(t, admin); n != 1 {
		t.Errorf("sessions = %d, want 1", n)
	}

	// The password was right, so the refusal leaves no failure counted.
	if account, source := f.failures(t, adminEmail); account+source != 0 {
		t.Errorf("the right password left %d and %d failures counted, want none", account, source)
	}

	f.exec(t, "UPDATE users SET status = 'active' WHERE id = $1", ops)

	if err := f.deleteOwn(admin, current.ID, goodPassword); err != nil {
		t.Errorf("Delete with another administrator: %v", err)
	}
}

// Where a login in front of the service replaces the built-in one, there is no password to ask for and no session whose
// age could tell when the user signed in; typing the confirmation is what is left.
func TestDeleteAccountWithoutReconfirmationAsksForTheConfirmationOnly(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	user := f.member(t, userEmail)

	deletion := accounts.NewAccountDeletion(accounts.AccountDeletionConfig{
		DB: store.NewDB(f.pool), Admins: accounts.NewAdmins([]string{adminEmail}), Clock: f.clock,
		WithoutReconfirmation: true,
	})

	err := deletion.Delete(context.Background(), accounts.DeleteAccountInput{UserID: user, Confirmation: "delete"})
	if !errors.Is(err, accounts.ErrDeletionNotConfirmed) {
		t.Errorf("Delete with another text: error %v, want ErrDeletionNotConfirmed", err)
	}

	f.requireNotDeleted(t, user)

	err = deletion.Delete(context.Background(), accounts.DeleteAccountInput{UserID: user, Confirmation: "DELETE"})
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}

	if n := f.count(t, "SELECT count(*) FROM users WHERE id = $1", user); n != 0 {
		t.Error("the account is still there")
	}
}

// The status is read when the request arrives, so a deletion whose account is disabled meanwhile must not go through:
// the
// next visit would open a new, active account.
func TestADisabledUserCannotDeleteTheirAccount(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	user := f.member(t, userEmail)

	if err := f.userAdmin().Disable(t.Context(), f.issuer(t), user, issuerClient()); err != nil {
		t.Fatalf("Disable: %v", err)
	}

	deletion := accounts.NewAccountDeletion(accounts.AccountDeletionConfig{
		DB: store.NewDB(f.pool), Admins: accounts.NewAdmins([]string{adminEmail}), Clock: f.clock,
		WithoutReconfirmation: true,
	})

	err := deletion.Delete(t.Context(), accounts.DeleteAccountInput{UserID: user, Confirmation: "DELETE"})
	if !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("Delete of a disabled account: error %v, want ErrNoSession", err)
	}

	f.requireNotDeleted(t, user)
}

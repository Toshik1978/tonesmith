package accounts_test

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove the reset link: an administrator or the operator issues it for an account, it works
// once, sets the password and ends every earlier session (001/FR-003, 001/FR-004, 001/FR-005, 001/FR-013,
// 001/FR-042).

const (
	userEmail = "user@example.com"
	// newPassword is the password a reset link sets in these tests.
	newPassword = "a brand new passphrase for the account"
	resetHours  = 24
)

// resetInput is what the holder of the reset link token submits: a new password and no display name.
func resetInput(token string) accounts.CompleteLinkInput {
	return accounts.CompleteLinkInput{
		Token:    token,
		Password: newPassword,
		Client:   auth.ClientInfo{UserAgent: "Firefox/140.0", IP: netip.MustParseAddr("192.0.2.7")},
	}
}

// member stores an active account for email whose password is goodPassword.
func (f *fixture) member(t *testing.T, email string) uuid.UUID {
	t.Helper()

	hash, err := f.hasher.Hash(t.Context(), goodPassword)
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}

	id := f.createUser(t, email)
	f.exec(t, "INSERT INTO password_credentials (user_id, hash, updated_at) VALUES ($1, $2, $3)", id, hash, issuedAt())

	return id
}

// resetLink issues a reset link for userID as actor and returns it with the token taken from its URL.
func (f *fixture) resetLink(t *testing.T, actor, userID uuid.UUID) (accounts.Link, string) {
	t.Helper()

	link, url, err := f.links.IssueResetLink(context.Background(), actor, userID, issuerClient())
	if err != nil {
		t.Fatalf("IssueResetLink: %v", err)
	}

	base, token, found := strings.Cut(url, "#")
	if !found || base != publicURL+"/link" {
		t.Fatalf("URL = %q, want %s/link#<token>", url, publicURL)
	}

	testutil.RegisterSecret(t, token)

	return link, token
}

func (f *fixture) revokeReset(t *testing.T, actor, userID uuid.UUID) {
	t.Helper()

	if err := f.links.RevokeResetLink(context.Background(), actor, userID, issuerClient()); err != nil {
		t.Fatalf("RevokeResetLink: %v", err)
	}
}

func (f *fixture) sessionFor(t *testing.T, userID uuid.UUID) string {
	t.Helper()

	_, token, err := f.sessions.Create(context.Background(), userID, auth.ClientInfo{})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	testutil.RegisterSecret(t, token)

	return token
}

func (f *fixture) signInWith(t *testing.T, signIn *auth.PasswordSignIn, password string) (auth.SignInResult, error) {
	t.Helper()

	result, err := signIn.SignIn(context.Background(), auth.SignInInput{Email: userEmail, Password: password})
	if err == nil {
		testutil.RegisterSecret(t, result.Token)

		return result, nil
	}

	return result, fmt.Errorf("signing in: %w", err)
}

// requirePassword checks which of the two passwords of these tests is the one of userID.
func (f *fixture) requirePassword(t *testing.T, userID uuid.UUID, want string) {
	t.Helper()

	var hash string

	err := f.pool.QueryRow(context.Background(), "SELECT hash FROM password_credentials WHERE user_id = $1", userID).
		Scan(&hash)
	if err != nil {
		t.Fatalf("reading the password: %v", err)
	}

	ok, err := f.hasher.Verify(t.Context(), want, hash)
	if err != nil || !ok {
		t.Errorf("the stored password is not %q (%v)", want, err)
	}
}

func (f *fixture) openResetLinks(t *testing.T, userID uuid.UUID) int {
	t.Helper()

	return f.count(t, `SELECT count(*) FROM one_time_links
		WHERE purpose = 'reset' AND user_id = $1 AND used_at IS NULL AND revoked_at IS NULL`, userID)
}

func (f *fixture) requireResetEvent(t *testing.T, kind string, actor, userID, linkID uuid.UUID) {
	t.Helper()

	n := f.count(t, `SELECT count(*) FROM security_events
		WHERE kind = $1 AND actor_user_id IS NOT DISTINCT FROM $2 AND target_user_id = $3 AND target_email IS NULL
			AND ip = $4 AND detail = jsonb_build_object('link_id', $5::text)`,
		kind, nullable(actor), userID, issuerClient().IP, linkID.String())
	if events := f.eventsOfKind(t, kind); n != 1 || len(events) != 1 {
		t.Errorf("%s events = %+v, want one by %v about %v naming the link %v", kind, events, actor, userID, linkID)
	}
}

// nullable is id as an argument of a query, NULL for no user.
func nullable(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil() {
		return nil
	}

	return &id
}

func TestIssueResetLinkTargetsTheAccountAndRecordsTheEvent(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)
	user := f.member(t, userEmail)

	link, token := f.resetLink(t, admin, user)

	want := accounts.Link{
		ID: link.ID, Purpose: accounts.PurposeReset, Email: userEmail,
		ExpiresAt: issuedAt().Add(resetHours * time.Hour),
	}
	if !sameLink(link, want) {
		t.Errorf("link = %+v, want %+v", link, want)
	}

	stored := f.storedLink(t, token)
	if stored.ID != link.ID || stored.Purpose != "reset" || stored.Email != "" || !stored.HasUser ||
		!stored.HasIssuer || !stored.ExpiresAt.Equal(want.ExpiresAt) {
		t.Errorf("stored link = %+v, want the reset link of the user, issued by the administrator", stored)
	}

	if f.count(t, "SELECT count(*) FROM one_time_links WHERE user_id = $1 AND issued_by = $2", user, admin) != 1 {
		t.Error("the link does not name the user and the issuer")
	}

	f.requireResetEvent(t, "reset_link_issued", admin, user, link.ID)
}

// sameLink compares what a link shows of itself.
func sameLink(a, b accounts.Link) bool {
	return a.ID == b.ID && a.Purpose == b.Purpose && a.Email == b.Email && a.ExpiresAt.Equal(b.ExpiresAt)
}

func TestTheOperatorIssuesAResetLinkWithoutAnActor(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	user := f.member(t, userEmail)

	link, url, err := f.links.IssueResetLink(context.Background(), uuid.Nil(), user, auth.ClientInfo{})
	if err != nil {
		t.Fatalf("IssueResetLink: %v", err)
	}

	_, token, _ := strings.Cut(url, "#")
	testutil.RegisterSecret(t, token)

	if stored := f.storedLink(t, token); stored.ID != link.ID || stored.HasIssuer {
		t.Errorf("stored link = %+v, want one that nobody issued", stored)
	}

	events := f.eventsOfKind(t, "reset_link_issued")
	if len(events) != 1 || events[0].HasActor || !events[0].HasTarget {
		t.Errorf("reset_link_issued events = %+v, want one without an actor", events)
	}
}

func TestResetLinksOfAnUnknownUserAreRefused(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)
	unknown := uuid.NewV7()

	_, _, err := f.links.IssueResetLink(context.Background(), admin, unknown, issuerClient())
	if !errors.Is(err, accounts.ErrUserNotFound) {
		t.Errorf("IssueResetLink = %v, want ErrUserNotFound", err)
	}

	err = f.links.RevokeResetLink(context.Background(), admin, unknown, issuerClient())
	if !errors.Is(err, accounts.ErrUserNotFound) {
		t.Errorf("RevokeResetLink = %v, want ErrUserNotFound", err)
	}

	if links, events := f.count(t, "SELECT count(*) FROM one_time_links"), f.events(t); links != 0 || len(events) != 0 {
		t.Errorf("%d links and events %+v, want nothing", links, events)
	}
}

func TestANewResetLinkEndsTheEarlierOneOfTheSameUserOnly(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)
	user, other := f.member(t, userEmail), f.member(t, "other@example.com")
	_, first := f.resetLink(t, admin, user)
	_, others := f.resetLink(t, admin, other)

	// An expired link that nobody used still holds the place of the open one.
	f.clock.Advance(resetHours * time.Hour)
	_, second := f.resetLink(t, admin, user)
	_, third := f.resetLink(t, admin, user)

	if !f.storedLink(t, first).Revoked || !f.storedLink(t, second).Revoked || f.storedLink(t, others).Revoked {
		t.Error("a new link must revoke the earlier ones of its user, and no other")
	}

	if _, err := f.links.InspectLink(context.Background(), third); err != nil {
		t.Errorf("InspectLink(the newest) = %v", err)
	}
}

func TestConcurrentResetLinksOfOneUserLeaveOneOpen(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)
	user := f.member(t, userEmail)

	const attempts = 6

	results := make(chan error, attempts)

	for range attempts {
		go func() {
			_, _, err := f.links.IssueResetLink(context.Background(), admin, user, issuerClient())
			results <- err
		}()
	}

	for range attempts {
		if err := <-results; err != nil {
			t.Errorf("IssueResetLink: %v", err)
		}
	}

	if n := f.openResetLinks(t, user); n != 1 {
		t.Errorf("open reset links = %d, want 1", n)
	}
}

func TestRevokeResetLinkClosesTheLinkAndRecordsTheEvent(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)
	user := f.member(t, userEmail)
	link, token := f.resetLink(t, admin, user)

	f.revokeReset(t, admin, user)

	_, err := f.links.InspectLink(context.Background(), token)
	requireLinkGone(t, err)

	_, err = f.links.CompleteLink(context.Background(), resetInput(token))
	requireLinkGone(t, err)
	f.requirePassword(t, user, goodPassword)
	f.requireResetEvent(t, "reset_link_revoked", admin, user, link.ID)
}

func TestRevokingWithNoOpenResetLinkChangesAndRecordsNothing(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)
	user := f.member(t, userEmail)

	f.revokeReset(t, admin, user)

	_, token := f.resetLink(t, admin, user)
	f.clock.Advance(resetHours * time.Hour)
	f.revokeReset(t, admin, user)

	if events := f.eventsOfKind(t, "reset_link_revoked"); len(events) != 0 || f.storedLink(t, token).Revoked {
		t.Errorf("events = %+v, want no revocation of an expired link", events)
	}
}

func TestAResetLinkStaysOpenForTheConfiguredTime(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	user := f.member(t, userEmail)
	_, token := f.resetLink(t, f.issuer(t), user)

	f.clock.Advance(resetHours*time.Hour - time.Second)

	if _, err := f.links.InspectLink(context.Background(), token); err != nil {
		t.Fatalf("InspectLink a second before the end: %v", err)
	}

	f.clock.Advance(time.Second)

	_, err := f.links.InspectLink(context.Background(), token)
	requireLinkGone(t, err)

	_, err = f.links.CompleteLink(context.Background(), resetInput(token))
	requireLinkGone(t, err)
	f.requirePassword(t, user, goodPassword)
}

func TestInspectLinkDescribesAResetLinkWithTheAccountsEmail(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	user := f.member(t, userEmail)
	issued, token := f.resetLink(t, f.issuer(t), user)

	link, err := f.links.InspectLink(context.Background(), token)
	if err != nil || !sameLink(link, issued) {
		t.Errorf("InspectLink = %+v, %v; want %+v", link, err, issued)
	}
}

func TestAResetLinkOfADisabledUserIsGoneUntilTheyAreEnabled(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := context.Background()
	admin := f.issuer(t)
	user := f.member(t, userEmail)
	f.exec(t, "UPDATE users SET status = 'disabled' WHERE id = $1", user)
	_, token := f.resetLink(t, admin, user)

	_, err := f.links.InspectLink(ctx, token)
	requireLinkGone(t, err)

	_, err = f.links.CompleteLink(ctx, resetInput(token))
	requireLinkGone(t, err)
	f.requirePassword(t, user, goodPassword)

	if f.storedLink(t, token).Used || f.sessionCount(t) != 0 {
		t.Error("a disabled user used the link or got a session")
	}

	f.exec(t, "UPDATE users SET status = 'active' WHERE id = $1", user)

	if _, err = f.links.CompleteLink(ctx, resetInput(token)); err != nil {
		t.Errorf("CompleteLink once enabled: %v", err)
	}
}

func TestCompleteResetLinkSetsThePasswordEndsEverySessionAndSignsTheUserIn(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := context.Background()
	user := f.member(t, userEmail)
	other := f.member(t, "other@example.com")
	earlier := []string{f.sessionFor(t, user), f.sessionFor(t, user)}
	others := f.sessionFor(t, other)
	link, token := f.resetLink(t, f.issuer(t), user)
	f.clock.Advance(time.Hour)

	input := resetInput(token)

	completion, err := f.links.CompleteLink(ctx, input)
	if err != nil {
		t.Fatalf("CompleteLink: %v", err)
	}

	testutil.RegisterSecret(t, completion.Token)

	if completion.UserID != user {
		t.Errorf("completion of %v, want %v", completion.UserID, user)
	}

	for i, session := range earlier {
		if _, err = f.sessions.Validate(ctx, session); !errors.Is(err, auth.ErrNoSession) {
			t.Errorf("earlier session %d: Validate = %v, want ErrNoSession", i, err)
		}
	}

	if _, err = f.sessions.Validate(ctx, others); err != nil {
		t.Errorf("the session of another user ended: %v", err)
	}

	session, err := f.sessions.Validate(ctx, completion.Token)
	if err != nil || session.UserID != user || session.IP != input.Client.IP {
		t.Errorf("the new session = %+v (%v), want one of the user", session, err)
	}

	f.requireResetStored(t, user, link.ID, input.Client.IP)
	f.requireOnlyTheNewPasswordSignsIn(t)
}

func (f *fixture) requireOnlyTheNewPasswordSignsIn(t *testing.T) {
	t.Helper()

	signIn := f.signIn(t)
	if _, err := f.signInWith(t, signIn, goodPassword); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Errorf("sign-in with the old password = %v, want ErrInvalidCredentials", err)
	}

	if _, err := f.signInWith(t, signIn, newPassword); err != nil {
		t.Errorf("sign-in with the new password: %v", err)
	}
}

// requireResetStored checks what completing the reset link linkID an hour after its issue, from ip, stored besides
// the password and the session: the link used, the time of the sign-in and the two events.
func (f *fixture) requireResetStored(t *testing.T, userID, linkID uuid.UUID, ip netip.Addr) {
	t.Helper()

	at := issuedAt().Add(time.Hour)

	if n := f.count(t, "SELECT count(*) FROM one_time_links WHERE id = $1 AND used_at = $2", linkID, at); n != 1 {
		t.Error("the link is not marked used")
	}

	if n := f.count(t, "SELECT count(*) FROM users WHERE id = $1 AND last_sign_in_at = $2", userID, at); n != 1 {
		t.Error("the sign-in time is not recorded")
	}

	rows, err := f.pool.Query(context.Background(), `
		SELECT kind || ' ' || detail::text FROM security_events
		WHERE kind IN ('password_changed', 'sign_in_succeeded') AND actor_user_id = $1 AND target_user_id = $1
			AND ip = $2
		ORDER BY id`, userID, ip)
	if err != nil {
		t.Fatalf("reading the events: %v", err)
	}

	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("reading the events: %v", err)
	}

	want := []string{
		`password_changed {"link_id": "` + linkID.String() + `"}`,
		`sign_in_succeeded {"method": "reset_link", "link_id": "` + linkID.String() + `"}`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("events = %q, want %q", got, want)
	}
}

func TestAResetLinkGivesAPasswordToAnAccountWithoutOne(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	user := f.createUser(t, userEmail)
	_, token := f.resetLink(t, f.issuer(t), user)

	completion, err := f.links.CompleteLink(context.Background(), resetInput(token))
	if err != nil {
		t.Fatalf("CompleteLink: %v", err)
	}

	testutil.RegisterSecret(t, completion.Token)
	f.requirePassword(t, user, newPassword)
}

func TestCompleteResetLinkRefusesAWeakPasswordAndChangesNothing(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := context.Background()
	user := f.member(t, userEmail)
	earlier := f.sessionFor(t, user)
	_, token := f.resetLink(t, f.issuer(t), user)

	input := resetInput(token)
	input.Password = "short"

	if _, err := f.links.CompleteLink(ctx, input); !errors.Is(err, auth.ErrWeakPassword) {
		t.Fatalf("CompleteLink = %v, want ErrWeakPassword", err)
	}

	f.requireResetUntouched(t, user, token, earlier)
}

// A reset that fails at its last write leaves the password, the sessions and the link as they were.
func TestCompleteResetLinkStoresAllOrNothing(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	user := f.member(t, userEmail)
	earlier := f.sessionFor(t, user)
	_, token := f.resetLink(t, f.issuer(t), user)
	f.exec(t, "ALTER TABLE security_events ADD CONSTRAINT no_sign_ins CHECK (kind <> 'sign_in_succeeded')")

	if _, err := f.links.CompleteLink(t.Context(), resetInput(token)); err == nil {
		t.Fatal("CompleteLink succeeded though its event cannot be stored")
	}

	f.requireResetUntouched(t, user, token, earlier)
}

func (f *fixture) requireResetUntouched(t *testing.T, userID uuid.UUID, token, session string) {
	t.Helper()

	f.requirePassword(t, userID, goodPassword)

	if _, err := f.sessions.Validate(context.Background(), session); err != nil {
		t.Errorf("the earlier session ended: %v", err)
	}

	if f.storedLink(t, token).Used || len(f.eventsOfKind(t, "password_changed")) != 0 {
		t.Error("the link was used or a change was recorded")
	}
}

func TestCompleteResetLinkSucceedsOnceUnderConcurrentUse(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	user := f.member(t, userEmail)
	_, token := f.resetLink(t, f.issuer(t), user)

	const attempts = 8

	results := make(chan error, attempts)

	for range attempts {
		go func() {
			_, err := f.links.CompleteLink(context.Background(), resetInput(token))
			results <- err
		}()
	}

	succeeded := 0

	for range attempts {
		switch err := <-results; {
		case err == nil:
			succeeded++
		case !errors.Is(err, accounts.ErrLinkGone):
			t.Errorf("error = %v, want nil or ErrLinkGone", err)
		}
	}

	if changes, sessions := len(f.eventsOfKind(t, "password_changed")), f.sessionCount(t); succeeded != 1 ||
		changes != 1 || sessions != 1 {
		t.Errorf("%d successes, %d changes, %d sessions; want one of each", succeeded, changes, sessions)
	}
}

// inTurn holds the row of userID, which every change of an account takes first, until both actions wait for it: first
// before second, the order in which they then run. It returns their errors.
func (f *fixture) inTurn(t *testing.T, userID uuid.UUID, first, second func() error) (error, error) {
	t.Helper()

	holder, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	defer func() { _ = holder.Rollback(context.Background()) }()

	_, err = holder.Exec(t.Context(), "SELECT 1 FROM users WHERE id = $1 FOR UPDATE", userID)
	if err != nil {
		t.Fatalf("locking the user: %v", err)
	}

	firstResult, secondResult := make(chan error, 1), make(chan error, 1)

	go func() { firstResult <- first() }()

	f.waitForLockWaits(t, 1)

	go func() { secondResult <- second() }()

	f.waitForLockWaits(t, 2)

	if err = holder.Rollback(t.Context()); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	return <-firstResult, <-secondResult
}

// resetRace is a user with a password and an open reset link, and the actions that race for them.
type resetRace struct {
	admin, user uuid.UUID
	token       string
	complete    func() error
	revoke      func() error
	issue       func() error
}

func (f *fixture) resetRace(t *testing.T) resetRace {
	t.Helper()

	race := resetRace{admin: f.issuer(t), user: f.member(t, userEmail)}
	_, race.token = f.resetLink(t, race.admin, race.user)
	race.complete = func() error {
		if _, err := f.links.CompleteLink(context.Background(), resetInput(race.token)); err != nil {
			return fmt.Errorf("completing: %w", err)
		}

		return nil
	}
	race.revoke = func() error {
		return f.links.RevokeResetLink(context.Background(), race.admin, race.user, issuerClient())
	}
	race.issue = func() error {
		_, _, err := f.links.IssueResetLink(context.Background(), race.admin, race.user, issuerClient())
		if err != nil {
			return fmt.Errorf("issuing: %w", err)
		}

		return nil
	}

	return race
}

func TestACompletionBeforeARevocationLeavesNothingToRevoke(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	race := f.resetRace(t)

	completed, revoked := f.inTurn(t, race.user, race.complete, race.revoke)
	if completed != nil || revoked != nil {
		t.Fatalf("completion = %v, revocation = %v", completed, revoked)
	}

	f.requirePassword(t, race.user, newPassword)

	if events := f.eventsOfKind(t, "reset_link_revoked"); len(events) != 0 || f.storedLink(t, race.token).Revoked {
		t.Errorf("a used link was revoked: %+v", events)
	}
}

func TestARevocationBeforeACompletionLeavesThePassword(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	race := f.resetRace(t)

	revoked, completed := f.inTurn(t, race.user, race.revoke, race.complete)
	if revoked != nil {
		t.Fatalf("revocation = %v", revoked)
	}

	requireLinkGone(t, completed)
	f.requirePassword(t, race.user, goodPassword)

	if f.sessionCount(t) != 0 || f.storedLink(t, race.token).Used {
		t.Error("a revoked link was used")
	}
}

func TestACompletionBeforeANewResetLinkLeavesTheNewOneOpen(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	race := f.resetRace(t)

	completed, issued := f.inTurn(t, race.user, race.complete, race.issue)
	if completed != nil || issued != nil {
		t.Fatalf("completion = %v, issue = %v", completed, issued)
	}

	f.requirePassword(t, race.user, newPassword)

	if n := f.openResetLinks(t, race.user); n != 1 || f.storedLink(t, race.token).Revoked {
		t.Errorf("open links = %d, want the new one, and the used one not revoked", n)
	}
}

func TestANewResetLinkBeforeACompletionEndsTheOldOne(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	race := f.resetRace(t)

	issued, completed := f.inTurn(t, race.user, race.issue, race.complete)
	if issued != nil {
		t.Fatalf("issue = %v", issued)
	}

	requireLinkGone(t, completed)
	f.requirePassword(t, race.user, goodPassword)
}

// The password was checked before the reset changed it, and the sign-in is stored after: it gets no session.
func TestASignInWithTheOldPasswordThatOverlapsTheResetGetsNoSession(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	race := f.resetRace(t)
	signIn := f.signIn(t)

	completed, signedIn := f.inTurn(t, race.user, race.complete, func() error {
		_, err := f.signInWith(t, signIn, goodPassword)

		return err
	})
	if completed != nil {
		t.Fatalf("completion = %v", completed)
	}

	if !errors.Is(signedIn, auth.ErrInvalidCredentials) {
		t.Errorf("sign-in = %v, want ErrInvalidCredentials", signedIn)
	}

	if n := f.sessionCount(t); n != 1 {
		t.Errorf("sessions = %d, want only the one of the reset", n)
	}
}

// A sign-in with the old password that gets there first is one of the earlier sessions, which the reset ends.
func TestAResetEndsTheSessionOfASignInThatCameJustBefore(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	race := f.resetRace(t)
	signIn := f.signIn(t)

	var session string

	signedIn, completed := f.inTurn(t, race.user, func() error {
		result, err := f.signInWith(t, signIn, goodPassword)
		session = result.Token

		return err
	}, race.complete)
	if signedIn != nil || completed != nil {
		t.Fatalf("sign-in = %v, completion = %v", signedIn, completed)
	}

	if _, err := f.sessions.Validate(context.Background(), session); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("Validate(the earlier session) = %v, want ErrNoSession", err)
	}
}

// Deleting the account takes the user's row before the links, as completing does, so neither deadlocks.
func TestACompletionThatOverlapsTheDeletionOfTheUserFindsNoLink(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	race := f.resetRace(t)
	deleted, completed := f.inTurn(t, race.user, func() error {
		if _, err := f.pool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", race.user); err != nil {
			return fmt.Errorf("deleting: %w", err)
		}

		return nil
	}, race.complete)
	if deleted != nil {
		t.Fatalf("deletion = %v", deleted)
	}

	requireLinkGone(t, completed)

	if n := f.count(t, "SELECT count(*) FROM users WHERE id = $1", race.user); n != 0 || f.sessionCount(t) != 0 {
		t.Error("something of the deleted user remains")
	}
}

// startSignIn gives password, which is that of the account of userEmail, and returns the token of the sign-in that
// waits for a code.
func (f *fixture) startSignIn(t *testing.T, signIn *auth.PasswordSignIn, password string) string {
	t.Helper()

	result, err := signIn.SignIn(context.Background(), auth.SignInInput{Email: userEmail, Password: password})
	if err != nil || result.Started == nil {
		t.Fatalf("SignIn = %+v, %v; want a started sign-in", result, err)
	}

	testutil.RegisterSecret(t, result.Started.Token)

	return result.Started.Token
}

// A reset keeps the app, so whoever holds the link still needs a code (001/FR-021).
func TestCompleteResetLinkOfAnAccountWithAnAuthenticatorStartsTheCodeStep(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := context.Background()
	user := f.member(t, userEmail)
	session, earlier := f.session(t, user)
	_, codes := raceAccount{f: f, user: user, session: session.ID}.setUpAuthenticator(t)
	signIn := f.signIn(t)
	before := f.startSignIn(t, signIn, goodPassword)
	link, token := f.resetLink(t, f.issuer(t), user)

	completion, err := f.links.CompleteLink(ctx, resetInput(token))
	if err != nil {
		t.Fatalf("CompleteLink: %v", err)
	}

	if completion.Started == nil || completion.Token != "" || completion.UserID != user {
		t.Fatalf("completion = %+v, want a started sign-in of the user and no session", completion)
	}

	testutil.RegisterSecret(t, completion.Started.Token)
	f.requireResetWithoutSession(t, user, link.ID, earlier)

	_, err = signIn.FinishWithCode(ctx, auth.CodeSignInInput{Token: before, Code: codes[0]})
	if !errors.Is(err, auth.ErrSignInExpired) {
		t.Errorf("the sign-in started with the old password = %v, want auth.ErrSignInExpired", err)
	}

	result, err := signIn.FinishWithCode(ctx, auth.CodeSignInInput{Token: completion.Started.Token, Code: codes[0]})
	if err != nil {
		t.Fatalf("FinishWithCode: %v", err)
	}

	testutil.RegisterSecret(t, result.Token)

	if session, err := f.sessions.Validate(ctx, result.Token); err != nil || session.UserID != user {
		t.Errorf("Validate = %+v, %v; want a session of the user", session, err)
	}
}

// requireResetWithoutSession checks what completing the reset link linkID stored for user, who has an authenticator,
// besides the step of the code.
func (f *fixture) requireResetWithoutSession(t *testing.T, userID, linkID uuid.UUID, earlier string) {
	t.Helper()

	f.requirePassword(t, userID, newPassword)

	if _, err := f.sessions.Validate(context.Background(), earlier); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("the earlier session: Validate = %v, want auth.ErrNoSession", err)
	}

	if f.count(t, "SELECT count(*) FROM sessions WHERE user_id = $1", userID) != 0 ||
		f.count(t, "SELECT count(*) FROM users WHERE id = $1 AND last_sign_in_at IS NULL", userID) != 1 ||
		len(f.eventsOfKind(t, "sign_in_succeeded")) != 0 {
		t.Error("the reset signed the user in")
	}

	if f.count(t, "SELECT count(*) FROM one_time_links WHERE id = $1 AND used_at IS NOT NULL", linkID) != 1 {
		t.Error("the link is not marked used")
	}

	if f.count(t, "SELECT count(*) FROM authenticators WHERE user_id = $1", userID) != 1 ||
		f.count(t, "SELECT count(*) FROM recovery_codes WHERE user_id = $1 AND used_at IS NULL", userID) != 10 {
		t.Error("the reset must keep the authenticator and its recovery codes")
	}
}

// Enabling an account again, or a new sign-in, brings back nothing of what an administrator ended.
func TestAStartedSignInEndsWithWhatAnAdministratorDoes(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	for name, end := range map[string]func(f *fixture, admin, user uuid.UUID) error{
		"disabling and enabling the account": func(f *fixture, admin, user uuid.UUID) error {
			return errors.Join(
				f.userAdmin().Disable(ctx, admin, user, issuerClient()),
				f.userAdmin().Enable(ctx, admin, user, issuerClient()),
			)
		},
		"ending the sessions": func(f *fixture, admin, user uuid.UUID) error {
			return f.userAdmin().EndSessions(ctx, admin, user, issuerClient())
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			admin, user := f.issuer(t), f.member(t, userEmail)
			session, _ := f.session(t, user)
			_, codes := raceAccount{f: f, user: user, session: session.ID}.setUpAuthenticator(t)
			signIn := f.signIn(t)
			token := f.startSignIn(t, signIn, goodPassword)

			if err := end(f, admin, user); err != nil {
				t.Fatalf("the change: %v", err)
			}

			_, err := signIn.FinishWithCode(ctx, auth.CodeSignInInput{Token: token, Code: codes[0]})
			if !errors.Is(err, auth.ErrSignInExpired) {
				t.Errorf("FinishWithCode = %v, want auth.ErrSignInExpired", err)
			}
		})
	}
}

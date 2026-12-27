package accounts_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

const (
	inviteeEmail = "newcomer@example.com"
	inviteDays   = 7
)

// The tests in this file prove invites: an administrator issues, lists and revokes them, and each works once, for the
// configured time, making an ordinary account for the invited address (001/FR-001, 001/FR-004, 001/FR-005,
// 001/FR-042).

// issuerClient is the client of the administrator in these tests.
func issuerClient() auth.ClientInfo {
	return auth.ClientInfo{UserAgent: "Firefox/140.0", IP: netip.MustParseAddr("192.0.2.7")}
}

// issuer creates the account of the administrator who issues the invites in a test and returns its ID.
func (f *fixture) issuer(t *testing.T) uuid.UUID {
	t.Helper()

	return f.createUser(t, adminEmail)
}

// issuing returns admin with a session of their own to issue links from, which end removes again without the links, or
// the operator for [uuid.Nil].
func (f *fixture) issuing(t *testing.T, admin uuid.UUID) (issuer accounts.Issuer, end func()) {
	t.Helper()

	if admin == uuid.Nil() {
		return accounts.Issuer{}, func() {}
	}

	id := uuid.NewV7()
	hash := sha256.Sum256(id[:])
	now := f.clock.Now()

	f.exec(t, `INSERT INTO sessions (id, token_hash, user_id, created_at, authenticated_at, last_used_at,
		idle_expires_at, absolute_expires_at) VALUES ($1, $2, $3, $4, $4, $4, $5, $5)`,
		id, hash[:], admin, now, now.Add(time.Hour))

	return accounts.Issuer{UserID: admin, SessionID: id}, func() {
		f.exec(t, "DELETE FROM sessions WHERE id = $1", id)
	}
}

// issueInvite issues an invite for email as admin.
func (f *fixture) issueInvite(t *testing.T, admin uuid.UUID, email string) (accounts.Link, string, error) {
	t.Helper()

	issuer, end := f.issuing(t, admin)
	defer end()

	return f.links.IssueInvite(context.Background(), issuer, email, issuerClient()) //nolint:wrapcheck // compared
}

// issueResetLink issues a reset link for userID as admin.
func (f *fixture) issueResetLink(t *testing.T, admin, userID uuid.UUID) (accounts.Link, string, error) {
	t.Helper()

	issuer, end := f.issuing(t, admin)
	defer end()

	return f.links.IssueResetLink(context.Background(), issuer, userID, issuerClient()) //nolint:wrapcheck // compared
}

// invite issues an invite for email as admin and returns it with the token taken from its URL.
func (f *fixture) invite(t *testing.T, admin uuid.UUID, email string) (accounts.Link, string) {
	t.Helper()

	link, url, err := f.issueInvite(t, admin, email)
	if err != nil {
		t.Fatalf("IssueInvite(%q): %v", email, err)
	}

	base, token, found := strings.Cut(url, "#")
	if !found || base != publicURL+"/link" {
		t.Fatalf("URL = %q, want %s/link#<token>", url, publicURL)
	}

	testutil.RegisterSecret(t, token)

	return link, token
}

// pending returns the invites listed as pending.
func (f *fixture) pending(t *testing.T) []accounts.Invite {
	t.Helper()

	invites, err := f.links.ListInvites(context.Background())
	if err != nil {
		t.Fatalf("ListInvites: %v", err)
	}

	return invites
}

// eventsOfKind returns the stored security events of one kind.
func (f *fixture) eventsOfKind(t *testing.T, kind string) []storedEvent {
	t.Helper()

	var found []storedEvent

	for _, event := range f.events(t) {
		if event.Kind == kind {
			found = append(found, event)
		}
	}

	return found
}

// requireAdminEvent checks that the one event of kind names admin as actor, the invited address and the client of
// the administrator, and holds the link's ID and nothing else.
func (f *fixture) requireAdminEvent(t *testing.T, kind string, admin, linkID uuid.UUID, at time.Time) {
	t.Helper()

	want := storedEvent{
		Kind: kind, HasActor: true, HasTargetEmail: true,
		Detail: `{"link_id": "` + linkID.String() + `"}`, OccurredAt: at,
	}
	if events := f.eventsOfKind(t, kind); len(events) != 1 || events[0] != want {
		t.Errorf("%s events = %+v, want only %+v", kind, events, want)
	}

	n := f.count(t, "SELECT count(*) FROM security_events WHERE kind = $1 AND actor_user_id = $2 "+
		"AND target_email = $3 AND ip = $4", kind, admin, inviteeEmail, issuerClient().IP)
	if n != 1 {
		t.Errorf("the %s event does not name the administrator, the invited address and the client", kind)
	}
}

func TestIssueInviteStoresOnlyTheTokenHashAndRecordsTheEvent(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)

	link, token := f.invite(t, admin, "  NewComer@Example.COM\t")

	if len(token) != 43 {
		t.Errorf("token length = %d, want 43 (32 bytes, unpadded base64url)", len(token))
	}

	want := accounts.Link{
		ID: link.ID, Purpose: accounts.PurposeInvite, Email: inviteeEmail,
		ExpiresAt: issuedAt().Add(inviteDays * 24 * time.Hour),
	}
	if link != want {
		t.Errorf("issued link = %+v, want %+v", link, want)
	}

	wantStored := linkState{
		ID: link.ID, Purpose: "invite", Email: inviteeEmail, HasIssuer: true,
		CreatedAt: issuedAt(), ExpiresAt: link.ExpiresAt,
	}
	if stored := f.storedLink(t, token); stored != wantStored {
		t.Errorf("stored link = %+v, want %+v (open, issued by the administrator)", stored, wantStored)
	}

	hash := sha256.Sum256([]byte(token))
	if f.count(t, "SELECT count(*) FROM one_time_links WHERE token_hash = $1 AND issued_by = $2",
		hash[:], admin) != 1 {
		t.Error("the link does not name who issued it")
	}

	f.requireAdminEvent(t, "invite_issued", admin, link.ID, issuedAt())
}

func TestAnInviteStaysOpenForTheConfiguredTime(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)
	f.links = f.serviceWithInviteTTL([]string{adminEmail}, 36*time.Hour)

	link, token := f.invite(t, admin, inviteeEmail)

	if want := issuedAt().Add(36 * time.Hour); !link.ExpiresAt.Equal(want) {
		t.Errorf("ExpiresAt = %v, want %v", link.ExpiresAt, want)
	}

	f.clock.Advance(36*time.Hour - time.Second)

	if info, err := f.links.InspectLink(t.Context(), token); err != nil || info != link {
		t.Errorf("InspectLink just before expiry = (%+v, %v), want %+v", info, err, link)
	}

	if invites := f.pending(t); len(invites) != 1 {
		t.Errorf("pending just before expiry = %+v, want the invite", invites)
	}

	f.clock.Advance(time.Second)

	_, err := f.links.InspectLink(t.Context(), token)
	requireLinkGone(t, err)

	_, err = f.links.CompleteLink(t.Context(), completeInput(token))
	requireLinkGone(t, err)

	if invites := f.pending(t); len(invites) != 0 {
		t.Errorf("pending after expiry = %+v, want none", invites)
	}
}

func TestIssueInviteRefusesAnAddressThatHasAnAccount(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)
	f.createUser(t, "Newcomer@Example.com")

	_, url, err := f.issueInvite(t, admin, " NEWCOMER@example.com ")
	if !errors.Is(err, accounts.ErrAccountExists) || url != "" {
		t.Fatalf("IssueInvite = (%q, %v), want ErrAccountExists and no URL", url, err)
	}

	if n := f.count(t, "SELECT count(*) FROM one_time_links"); n != 0 || len(f.events(t)) != 0 {
		t.Errorf("a refused invite left %d links and events %+v", n, f.events(t))
	}
}

// Administrator rights come from the configuration alone, so a configured address is invited like any other and its
// account is an administrator's.
func TestAConfiguredAdministratorWithoutAnAccountCanBeInvited(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	_, token := f.invite(t, f.issuer(t), "ops@example.com")

	if _, err := f.links.CompleteLink(t.Context(), completeInput(token)); err != nil {
		t.Fatalf("CompleteLink: %v", err)
	}

	if f.count(t, "SELECT count(*) FROM users WHERE email = 'ops@example.com'") != 1 {
		t.Error("no account for the invited administrator")
	}
}

func TestANewInviteEndsTheEarlierOneForTheSameAddressOnly(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)

	first, firstToken := f.invite(t, admin, inviteeEmail)
	_, otherToken := f.invite(t, admin, "other@example.com")

	f.clock.Advance(time.Hour)

	second, secondToken := f.invite(t, admin, "NEWCOMER@example.com")

	if second.ID == first.ID || !f.storedLink(t, firstToken).Revoked {
		t.Error("the earlier invite was not ended by the new one")
	}

	_, err := f.links.InspectLink(t.Context(), firstToken)
	requireLinkGone(t, err)

	for name, token := range map[string]string{"new": secondToken, "other address's": otherToken} {
		if _, inspectErr := f.links.InspectLink(t.Context(), token); inspectErr != nil {
			t.Errorf("InspectLink(%s invite): %v, want it open", name, inspectErr)
		}
	}

	if invites := f.pending(t); len(invites) != 2 {
		t.Errorf("pending = %+v, want the two open invites", invites)
	}
}

func TestConcurrentInvitesOfOneAddressLeaveOnePending(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)

	var done sync.WaitGroup

	for range 6 {
		done.Go(func() {
			_, _, err := f.issueInvite(t, admin, inviteeEmail)
			if err != nil {
				t.Errorf("IssueInvite: %v", err)
			}
		})
	}

	done.Wait()

	if invites := f.pending(t); len(invites) != 1 {
		t.Errorf("pending = %+v, want exactly one", invites)
	}
}

// A completion that commits while a new invite is being issued leaves no open invite for the account it made.
func TestIssueInviteSeesAnAccountThatACompletionIsMaking(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)
	_, token := f.invite(t, admin, inviteeEmail)
	hash := sha256.Sum256([]byte(token))

	completing, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	defer func() { _ = completing.Rollback(context.Background()) }()

	_, err = completing.Exec(t.Context(), "UPDATE one_time_links SET used_at = $2 WHERE token_hash = $1",
		hash[:], issuedAt())
	if err != nil {
		t.Fatalf("using the link: %v", err)
	}

	_, err = completing.Exec(t.Context(), "INSERT INTO users (id, email, display_name, status, created_at) "+
		"VALUES ($1, $2, 'Existing', 'active', $3)", uuid.NewV7(), inviteeEmail, issuedAt())
	if err != nil {
		t.Fatalf("creating the account: %v", err)
	}

	issued := make(chan error, 1)

	go func() {
		_, _, issueErr := f.issueInvite(t, admin, inviteeEmail)
		issued <- issueErr
	}()

	testutil.WaitForLockWait(t, f.pool)

	if err := completing.Commit(t.Context()); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	if err := <-issued; !errors.Is(err, accounts.ErrAccountExists) {
		t.Errorf("IssueInvite = %v, want ErrAccountExists", err)
	}

	if n := f.count(t, "SELECT count(*) FROM one_time_links"); n != 1 {
		t.Errorf("%d links, want only the used one", n)
	}
}

func TestListInvitesShowsTheOpenInvitesOldestFirst(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)

	revoked, _ := f.invite(t, admin, "revoked@example.com")
	f.clock.Advance(time.Minute)

	_, usedToken := f.invite(t, admin, "used@example.com")
	f.clock.Advance(time.Minute)

	older, _ := f.invite(t, admin, "z-older@example.com")
	f.clock.Advance(time.Minute)

	newer, _ := f.invite(t, admin, "a-newer@example.com")

	f.issue(t, "ops@example.com")

	if err := f.links.RevokeInvite(t.Context(), admin, revoked.ID, issuerClient()); err != nil {
		t.Fatalf("RevokeInvite: %v", err)
	}

	if _, err := f.links.CompleteLink(t.Context(), completeInput(usedToken)); err != nil {
		t.Fatalf("CompleteLink: %v", err)
	}

	want := []accounts.Invite{
		{
			ID: older.ID, Email: "z-older@example.com",
			CreatedAt: issuedAt().Add(2 * time.Minute), ExpiresAt: older.ExpiresAt,
		},
		{
			ID: newer.ID, Email: "a-newer@example.com",
			CreatedAt: issuedAt().Add(3 * time.Minute), ExpiresAt: newer.ExpiresAt,
		},
	}
	if got := f.pending(t); !slices.Equal(got, want) {
		t.Errorf("ListInvites = %+v, want %+v", got, want)
	}
}

func TestRevokeInviteClosesTheInviteAndRecordsTheEvent(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)
	link, token := f.invite(t, admin, inviteeEmail)
	f.clock.Advance(time.Hour)

	if err := f.links.RevokeInvite(t.Context(), admin, link.ID, issuerClient()); err != nil {
		t.Fatalf("RevokeInvite: %v", err)
	}

	_, err := f.links.InspectLink(t.Context(), token)
	requireLinkGone(t, err)

	_, err = f.links.CompleteLink(t.Context(), completeInput(token))
	requireLinkGone(t, err)

	if count := f.userCount(t); count != 1 {
		t.Errorf("users = %d, want only the administrator", count)
	}

	if invites := f.pending(t); len(invites) != 0 {
		t.Errorf("pending = %+v, want none", invites)
	}

	f.requireAdminEvent(t, "invite_revoked", admin, link.ID, issuedAt().Add(time.Hour))

	err = f.links.RevokeInvite(t.Context(), admin, link.ID, issuerClient())
	if !errors.Is(err, accounts.ErrInviteNotFound) {
		t.Errorf("second RevokeInvite = %v, want ErrInviteNotFound", err)
	}
}

func TestRevokeInviteRefusesWhatIsNotAnOpenInvite(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)

	used, usedToken := f.invite(t, admin, "used@example.com")
	if _, err := f.links.CompleteLink(t.Context(), completeInput(usedToken)); err != nil {
		t.Fatalf("CompleteLink: %v", err)
	}

	expired, _ := f.invite(t, admin, "expired@example.com")
	f.clock.Advance(inviteDays * 24 * time.Hour)

	setup, setupToken := f.issue(t, "ops@example.com")

	for name, id := range map[string]uuid.UUID{
		"used": used.ID, "expired": expired.ID, "setup link": setup.ID, "unknown": uuid.NewV7(),
	} {
		err := f.links.RevokeInvite(t.Context(), admin, id, issuerClient())
		if !errors.Is(err, accounts.ErrInviteNotFound) {
			t.Errorf("RevokeInvite(%s) = %v, want ErrInviteNotFound", name, err)
		}
	}

	if events := f.eventsOfKind(t, "invite_revoked"); len(events) != 0 {
		t.Errorf("invite_revoked events = %+v, want none", events)
	}

	if f.storedLink(t, usedToken).Revoked || f.storedLink(t, setupToken).Revoked {
		t.Error("a refused revocation revoked a link")
	}
}

// lockLink holds the row of the link that token names until the returned function is called.
func (f *fixture) lockLink(t *testing.T, token string) (release func()) {
	t.Helper()

	hash := sha256.Sum256([]byte(token))

	holder, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = holder.Rollback(context.Background()) })

	_, err = holder.Exec(t.Context(), "SELECT 1 FROM one_time_links WHERE token_hash = $1 FOR UPDATE", hash[:])
	if err != nil {
		t.Fatalf("locking the link: %v", err)
	}

	return func() {
		if rollbackErr := holder.Rollback(t.Context()); rollbackErr != nil {
			t.Errorf("Rollback: %v", rollbackErr)
		}
	}
}

func TestOfTwoSimultaneousRevocationsExactlyOneSucceeds(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)
	other := f.createUser(t, "ops@example.com")
	link, token := f.invite(t, admin, inviteeEmail)
	release := f.lockLink(t, token)
	results := make(chan error, 2)

	for _, actor := range []uuid.UUID{admin, other} {
		go func() { results <- f.links.RevokeInvite(context.Background(), actor, link.ID, issuerClient()) }()
	}

	f.waitForLockWaits(t, 2)
	release()

	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}

	if first != nil || !errors.Is(second, accounts.ErrInviteNotFound) {
		t.Errorf("results = %v and %v, want one success and ErrInviteNotFound", first, second)
	}

	if events := f.eventsOfKind(t, "invite_revoked"); len(events) != 1 {
		t.Errorf("invite_revoked events = %+v, want one", events)
	}
}

// The one that reaches the link first wins, in either order, and the other changes nothing.
func TestOfACompletionAndARevocationAtOnceExactlyOneWins(t *testing.T) {
	t.Parallel()

	for name, revocationFirst := range map[string]bool{"revocation first": true, "completion first": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			admin := f.issuer(t)
			link, token := f.invite(t, admin, inviteeEmail)
			release := f.lockLink(t, token)

			revoked, completed := make(chan error, 1), make(chan error, 1)
			revoke := func() {
				revoked <- f.links.RevokeInvite(context.Background(), admin, link.ID, issuerClient())
			}
			complete := func() {
				_, err := f.links.CompleteLink(context.Background(), completeInput(token))
				completed <- err
			}

			first, second := revoke, complete
			if !revocationFirst {
				first, second = complete, revoke
			}

			go first()
			f.waitForLockWaits(t, 1)

			go second()
			f.waitForLockWaits(t, 2)
			release()

			revokeErr, completeErr := <-revoked, <-completed

			if revocationFirst {
				requireLinkGone(t, completeErr)
				f.requireOutcome(t, revokeErr, 1, 0)

				return
			}

			if !errors.Is(revokeErr, accounts.ErrInviteNotFound) {
				t.Errorf("RevokeInvite = %v, want ErrInviteNotFound", revokeErr)
			}

			f.requireOutcome(t, completeErr, 0, 1)
		})
	}
}

// requireOutcome checks that the winner of a race succeeded and that the stored state is its alone.
func (f *fixture) requireOutcome(t *testing.T, winner error, revocations, completions int) {
	t.Helper()

	if winner != nil {
		t.Errorf("the winner failed: %v", winner)
	}

	if n := len(f.eventsOfKind(t, "invite_revoked")); n != revocations {
		t.Errorf("%d invite_revoked events, want %d", n, revocations)
	}

	used, users, sessions := len(f.eventsOfKind(t, "invite_used")), f.userCount(t), f.sessionCount(t)
	if used != completions || users != 1+completions || sessions != completions {
		t.Errorf("%d invite_used events, %d users, %d sessions after %d completions",
			used, users, sessions, completions)
	}
}

func TestCompleteInviteCreatesTheAccountSignsInAndRecordsTheEvents(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	link, token := f.invite(t, f.issuer(t), inviteeEmail)
	f.clock.Advance(time.Hour)
	completedAt := issuedAt().Add(time.Hour)

	input := completeInput(token)
	input.Client = auth.ClientInfo{UserAgent: "Firefox/140.0", IP: netip.MustParseAddr("192.0.2.5")}

	completion, err := f.links.CompleteLink(t.Context(), input)
	if err != nil {
		t.Fatalf("CompleteLink: %v", err)
	}

	accountsMade := f.count(t, "SELECT count(*) FROM users WHERE id = $1 AND email = $2 AND display_name = $3 "+
		"AND status = 'active' AND created_at = $4 AND last_sign_in_at = $4",
		completion.UserID, inviteeEmail, goodName, completedAt)
	if accountsMade != 1 {
		t.Error("no active account for the invited address, created and signed in at completion")
	}

	session, err := f.sessions.Validate(t.Context(), completion.Token)
	if err != nil || session.UserID != completion.UserID {
		t.Errorf("Validate(the completion's token) = (%+v, %v), want the new user's session", session, err)
	}

	signedIn, err := f.signIn(t).SignIn(t.Context(), auth.SignInInput{Email: inviteeEmail, Password: goodPassword})
	if err != nil || signedIn.UserID != completion.UserID {
		t.Errorf("SignIn = (%v, %v), want the new user %v", signedIn.UserID, err, completion.UserID)
	}

	if !f.storedLink(t, token).Used || len(f.pending(t)) != 0 {
		t.Error("the completed invite is not used up")
	}

	f.requireCompletionEvents(t, completion.UserID, link.ID, input.Client.IP)

	_, err = f.links.CompleteLink(t.Context(), completeInput(token))
	requireLinkGone(t, err)
}

// requireCompletionEvents checks invite_used and the sign-in of userID. invite_used names the new user by ID only:
// an address stored in the event would outlive the account.
func (f *fixture) requireCompletionEvents(t *testing.T, userID, linkID uuid.UUID, ip netip.Addr) {
	t.Helper()

	want := storedEvent{
		Kind: "invite_used", HasActor: true, HasTarget: true,
		Detail: `{"link_id": "` + linkID.String() + `"}`, OccurredAt: issuedAt().Add(time.Hour),
	}
	if events := f.eventsOfKind(t, "invite_used"); len(events) != 1 || events[0] != want {
		t.Errorf("invite_used events = %+v, want only %+v", events, want)
	}

	named := f.count(t, "SELECT count(*) FROM security_events WHERE kind = 'invite_used' AND actor_user_id = $1 "+
		"AND target_user_id = $1 AND ip = $2", userID, ip)
	if named != 1 {
		t.Error("invite_used does not name the new user and their client")
	}

	wantDetail := `{"method": "invite_link", "link_id": "` + linkID.String() + `"}`
	if detail := f.signInDetail(t); detail != wantDetail {
		t.Errorf("sign-in event detail = %s, want %s", detail, wantDetail)
	}
}

func TestCompleteInviteRefusesBadInputAndAnExistingAccountAndKeepsTheInviteOpen(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	_, token := f.invite(t, f.issuer(t), inviteeEmail)

	_, err := f.links.CompleteLink(t.Context(),
		accounts.CompleteLinkInput{Token: token, DisplayName: "  ", Password: goodPassword})
	if !errors.Is(err, accounts.ErrInvalidDisplayName) {
		t.Errorf("blank display name: error = %v, want ErrInvalidDisplayName", err)
	}

	_, err = f.links.CompleteLink(t.Context(),
		accounts.CompleteLinkInput{Token: token, DisplayName: goodName, Password: "short"})
	if !errors.Is(err, auth.ErrWeakPassword) {
		t.Errorf("weak password: error = %v, want ErrWeakPassword", err)
	}

	f.createUser(t, "NEWCOMER@example.com")

	_, err = f.links.CompleteLink(t.Context(), completeInput(token))
	if !errors.Is(err, accounts.ErrAccountExists) {
		t.Errorf("an account meanwhile: error = %v, want ErrAccountExists", err)
	}

	if f.storedLink(t, token).Used || len(f.eventsOfKind(t, "invite_used")) != 0 || f.sessionCount(t) != 0 {
		t.Error("a refused completion used the invite, recorded its use or signed somebody in")
	}
}

func TestCompleteInviteSucceedsOnceUnderConcurrentUse(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	_, token := f.invite(t, f.issuer(t), inviteeEmail)

	var done sync.WaitGroup

	results := make([]error, 8)

	for i := range results {
		done.Go(func() {
			_, results[i] = f.links.CompleteLink(context.Background(), completeInput(token))
		})
	}

	done.Wait()

	succeeded := 0

	for i, err := range results {
		switch {
		case err == nil:
			succeeded++
		case !errors.Is(err, accounts.ErrLinkGone):
			t.Errorf("attempt %d: error = %v, want nil or ErrLinkGone", i, err)
		}
	}

	if succeeded != 1 {
		t.Errorf("%d completions succeeded, want exactly 1", succeeded)
	}

	f.requireOutcome(t, nil, 0, 1)
}

// An action on an invite whose event cannot be stored does not happen.
func TestAnInviteActionIsStoredWithItsEventOrNotAtAll(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)
	link, token := f.invite(t, admin, inviteeEmail)
	f.exec(t, "ALTER TABLE security_events ADD CONSTRAINT no_more CHECK (false) NOT VALID")

	if _, _, err := f.issueInvite(t, admin, inviteeEmail); err == nil {
		t.Error("IssueInvite succeeded without its event")
	}

	if err := f.links.RevokeInvite(t.Context(), admin, link.ID, issuerClient()); err == nil {
		t.Error("RevokeInvite succeeded without its event")
	}

	if _, err := f.links.CompleteLink(t.Context(), completeInput(token)); err == nil {
		t.Error("CompleteLink succeeded without its events")
	}

	stored := f.storedLink(t, token)
	if stored.Used || stored.Revoked || f.count(t, "SELECT count(*) FROM one_time_links") != 1 || f.userCount(t) != 1 {
		t.Error("an action without its event left a change behind")
	}
}

// Whoever kept a link must not get in with it once its issuer is no administrator any more, and enabling the issuer
// again does not bring it back. A link of the operator has no issuer and stays.
func TestTheLinksOfAnIssuerEndWithTheirAccess(t *testing.T) {
	t.Parallel()

	for name, cutOff := range map[string]func(t *testing.T, f *fixture, admin, issuer uuid.UUID) *accounts.Links{
		"disabled": func(t *testing.T, f *fixture, admin, issuer uuid.UUID) *accounts.Links {
			t.Helper()

			service := f.userAdmin()
			if err := service.Disable(t.Context(), admin, issuer, issuerClient()); err != nil {
				t.Fatalf("Disable: %v", err)
			}

			if err := service.Enable(t.Context(), admin, issuer, issuerClient()); err != nil {
				t.Fatalf("Enable: %v", err)
			}

			return f.links
		},
		"deleted": func(t *testing.T, f *fixture, admin, issuer uuid.UUID) *accounts.Links {
			t.Helper()

			if err := f.userAdmin().Delete(t.Context(), admin, issuer, issuerClient()); err != nil {
				t.Fatalf("Delete: %v", err)
			}

			return f.links
		},
		"signed out by an administrator": func(t *testing.T, f *fixture, admin, issuer uuid.UUID) *accounts.Links {
			t.Helper()

			if err := f.userAdmin().EndSessions(t.Context(), admin, issuer, issuerClient()); err != nil {
				t.Fatalf("EndSessions: %v", err)
			}

			return f.links
		},
		"given a new password by a reset": func(t *testing.T, f *fixture, admin, issuer uuid.UUID) *accounts.Links {
			t.Helper()

			_, token := f.resetLink(t, admin, issuer)

			completion, err := f.links.CompleteLink(t.Context(), resetInput(token))
			if err != nil {
				t.Fatalf("CompleteLink: %v", err)
			}

			testutil.RegisterSecret(t, completion.Token)

			return f.links
		},
		"no longer configured": func(_ *testing.T, f *fixture, _, _ uuid.UUID) *accounts.Links {
			return f.service([]string{adminEmail})
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			admin, issuer := f.issuer(t), f.createUser(t, opsEmail)
			_, invite := f.invite(t, issuer, "invited@example.com")
			_, reset := f.resetLink(t, issuer, f.member(t, userEmail))
			_, kept := f.invite(t, admin, "kept@example.com")
			_, operators := f.resetLink(t, uuid.Nil(), f.member(t, "other@example.com"))

			links := cutOff(t, f, admin, issuer)

			for _, token := range []string{invite, reset} {
				_, err := links.InspectLink(t.Context(), token)
				requireLinkGone(t, err)
			}

			for _, token := range []string{kept, operators} {
				if _, err := links.InspectLink(t.Context(), token); err != nil {
					t.Errorf("a link of somebody else: %v", err)
				}
			}
		})
	}
}

// A request that was let in before its session ended must not leave a link behind: what ended the session has revoked
// the links of the issuer already.
func TestALinkIsNotIssuedAfterTheSessionOfItsIssuerEnded(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)
	issuer, _ := f.issuing(t, admin)

	ended, issued := f.inTurn(t, admin, func() error {
		return f.userAccount().EndAllSessions(context.Background(), admin, issuerClient())
	}, func() error {
		_, _, err := f.links.IssueInvite(context.Background(), issuer, inviteeEmail, issuerClient())

		return err //nolint:wrapcheck // compared by the test as it is
	})
	if ended != nil || !errors.Is(issued, auth.ErrNoSession) {
		t.Errorf("EndAllSessions = %v, IssueInvite = %v, want nil and auth.ErrNoSession", ended, issued)
	}

	if n := f.count(t, "SELECT count(*) FROM one_time_links"); n != 0 {
		t.Errorf("%d links were stored, want none", n)
	}
}

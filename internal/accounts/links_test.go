package accounts_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

const (
	publicURL      = "https://tonesmith.example.com"
	adminEmail     = "admin@example.com"
	goodPassword   = "correct horse battery staple"
	goodName       = "Ada Lovelace"
	setupLinkHours = 24
)

// The tests in this file prove the setup link: only a configured administrator without an account gets one, and it
// works once, for 24 hours (001/FR-001, 001/FR-003, 001/FR-005, 001/FR-006).

// issuedAt is the fake clock time at which the links in these tests are issued.
func issuedAt() time.Time { return time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC) }

// cheapHashParams keep argon2id fast in tests; the parameters do not change what the service does.
func cheapHashParams() auth.HashParams {
	return auth.HashParams{Memory: 64, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32}
}

type fixture struct {
	pool     *pgxpool.Pool
	queries  *dbq.Queries
	clock    *clock.FakeClock
	random   *clock.FakeRandom
	hasher   *auth.Hasher
	policy   *auth.PasswordPolicy
	sessions *auth.Sessions
	links    *accounts.Links
}

// newFixture returns a link service on a fresh database whose configured administrators are adminEmail and
// ops@example.com.
func newFixture(t *testing.T) *fixture {
	t.Helper()

	policy, err := auth.NewPasswordPolicy()
	if err != nil {
		t.Fatalf("NewPasswordPolicy: %v", err)
	}

	pool := testutil.MigratedPool(t)
	random := clock.NewFakeRandom()
	f := &fixture{
		pool:    pool,
		queries: dbq.New(pool),
		clock:   clock.NewFakeClock(issuedAt()),
		random:  random,
		hasher:  auth.NewHasher(random, cheapHashParams(), 4),
		policy:  policy,
	}
	f.sessions = auth.NewSessions(auth.SessionsConfig{
		DB:              store.NewDB(pool),
		Clock:           f.clock,
		Random:          random,
		IdleTimeout:     14 * 24 * time.Hour,
		AbsoluteTimeout: 30 * 24 * time.Hour,
	})
	f.links = f.service([]string{adminEmail, "ops@example.com"})

	// Every test of the package starts here, so the password its tests submit is registered by default.
	testutil.RegisterSecret(t, goodPassword)

	return f
}

// service returns a link service on the fixture's database and clock with the given administrator list.
func (f *fixture) service(admins []string) *accounts.Links {
	return accounts.NewLinks(accounts.LinksConfig{
		DB:        store.NewDB(f.pool),
		Admins:    accounts.NewAdmins(admins),
		Hasher:    f.hasher,
		Policy:    f.policy,
		Sessions:  f.sessions,
		PublicURL: publicURL,
		Clock:     f.clock,
		Random:    f.random,
	})
}

// issue issues a setup link for email and returns it with the token taken from its URL.
func (f *fixture) issue(t *testing.T, email string) (accounts.Link, string) {
	t.Helper()

	link, url, err := f.links.IssueSetupLink(context.Background(), email)
	if err != nil {
		t.Fatalf("IssueSetupLink(%q): %v", email, err)
	}

	base, token, found := strings.Cut(url, "#")
	if !found || base != publicURL+"/link" {
		t.Fatalf("URL = %q, want %s/link#<token>", url, publicURL)
	}

	testutil.RegisterSecret(t, token)

	return link, token
}

// linkState is what the tests compare of a stored link.
type linkState struct {
	ID                   uuid.UUID
	Purpose, Email       string
	HasUser, HasIssuer   bool
	Used, Revoked        bool
	CreatedAt, ExpiresAt time.Time
}

// storedLink reads the link that token names, found by the hash that alone is stored of it.
func (f *fixture) storedLink(t *testing.T, token string) linkState {
	t.Helper()

	hash := sha256.Sum256([]byte(token))

	rows, err := f.pool.Query(context.Background(), `
		SELECT id, purpose, coalesce(email, ''), user_id IS NOT NULL, issued_by IS NOT NULL, used_at IS NOT NULL,
			revoked_at IS NOT NULL, created_at AT TIME ZONE 'UTC', expires_at AT TIME ZONE 'UTC'
		FROM one_time_links WHERE token_hash = $1`, hash[:])
	if err != nil {
		t.Fatalf("reading the stored link: %v", err)
	}

	link, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[linkState])
	if err != nil {
		t.Fatalf("reading the stored link: %v", err)
	}

	return link
}

// count returns the number that query selects.
func (f *fixture) count(t *testing.T, query string, args ...any) int {
	t.Helper()

	var n int
	if err := f.pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("counting: %v", err)
	}

	return n
}

func (f *fixture) userCount(t *testing.T) int {
	t.Helper()

	return f.count(t, "SELECT count(*) FROM users")
}

func (f *fixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()

	if _, err := f.pool.Exec(context.Background(), query, args...); err != nil {
		t.Fatalf("Exec: %v", err)
	}
}

// createUser stores an active account for email.
func (f *fixture) createUser(t *testing.T, email string) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	f.exec(t, "INSERT INTO users (id, email, display_name, status, created_at) VALUES ($1, $2, 'Existing', "+
		"'active', $3)", id, email, issuedAt())

	return id
}

// storedEvent is what the tests compare of a security event.
type storedEvent struct {
	Kind                                string
	HasActor, HasTarget, HasTargetEmail bool
	Detail                              string
	OccurredAt                          time.Time
}

func (f *fixture) events(t *testing.T) []storedEvent {
	t.Helper()

	rows, err := f.pool.Query(context.Background(), `
		SELECT kind, actor_user_id IS NOT NULL, target_user_id IS NOT NULL, target_email IS NOT NULL, detail::text,
			occurred_at AT TIME ZONE 'UTC'
		FROM security_events ORDER BY occurred_at, id`)
	if err != nil {
		t.Fatalf("reading security events: %v", err)
	}

	events, err := pgx.CollectRows(rows, pgx.RowToStructByPos[storedEvent])
	if err != nil {
		t.Fatalf("reading security events: %v", err)
	}

	return events
}

// signIns counts the sign_in_succeeded security events.
func (f *fixture) signIns(t *testing.T) int {
	t.Helper()

	return f.count(t, "SELECT count(*) FROM security_events WHERE kind = 'sign_in_succeeded'")
}

// sessionCount counts the stored sessions.
func (f *fixture) sessionCount(t *testing.T) int {
	t.Helper()

	return f.count(t, "SELECT count(*) FROM sessions")
}

func requireLinkGone(t *testing.T, err error) {
	t.Helper()

	if !errors.Is(err, accounts.ErrLinkGone) {
		t.Fatalf("error = %v, want ErrLinkGone", err)
	}
}

func completeInput(token string) accounts.CompleteLinkInput {
	return accounts.CompleteLinkInput{Token: token, DisplayName: goodName, Password: goodPassword}
}

func TestIssueSetupLinkStoresOnlyTheTokenHashAndRecordsTheEvent(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	link, token := f.issue(t, adminEmail)

	if len(token) != 43 {
		t.Errorf("token length = %d, want 43 (32 bytes, unpadded base64url)", len(token))
	}

	if want := issuedAt().Add(setupLinkHours * time.Hour); !link.ExpiresAt.Equal(want) {
		t.Errorf("ExpiresAt = %v, want %v", link.ExpiresAt, want)
	}

	wantLink := accounts.Link{
		ID: link.ID, Purpose: accounts.PurposeSetup, Email: adminEmail, ExpiresAt: link.ExpiresAt,
	}
	if link != wantLink {
		t.Errorf("issued link = %+v, want %+v", link, wantLink)
	}

	wantStored := linkState{
		ID: link.ID, Purpose: "setup", Email: adminEmail, CreatedAt: issuedAt(), ExpiresAt: link.ExpiresAt,
	}
	if stored := f.storedLink(t, token); stored != wantStored {
		t.Errorf("stored link = %+v, want %+v (open, no target user, issued by no one)", stored, wantStored)
	}

	wantEvent := storedEvent{
		Kind: "setup_link_issued", HasTargetEmail: true, OccurredAt: issuedAt(),
		Detail: `{"link_id": "` + link.ID.String() + `"}`,
	}
	if events := f.events(t); len(events) != 1 || events[0] != wantEvent {
		t.Errorf("security events = %+v, want only %+v", events, wantEvent)
	}

	if n := f.count(t, "SELECT count(*) FROM security_events WHERE target_email = $1", adminEmail); n != 1 {
		t.Error("the event does not name the address the link is for")
	}
}

// An account is stored under the spelling that sign-in looks up, however the address was typed for the link. The
// second spelling holds a letter that Go and PostgreSQL do not lower-case alike.
func TestASetupLinkMakesAnAccountThatSignInFinds(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct{ configured, typed, stored string }{
		"upper case and spaces": {adminEmail, "  Admin@Example.COM\t", adminEmail},
		"a dotted capital I":    {"ilse@example.com", "\u0130lse@example.com", "ilse@example.com"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			links := f.service([]string{tt.configured})

			link, url, err := links.IssueSetupLink(t.Context(), tt.typed)
			if err != nil {
				t.Fatalf("IssueSetupLink: %v", err)
			}

			_, token, _ := strings.Cut(url, "#")
			testutil.RegisterSecret(t, token)

			if link.Email != tt.stored || f.storedLink(t, token).Email != tt.stored {
				t.Errorf("link email = %q, want %q", link.Email, tt.stored)
			}

			completion, err := links.CompleteLink(t.Context(), completeInput(token))
			if err != nil {
				t.Fatalf("CompleteLink: %v", err)
			}

			if n := f.count(t, "SELECT count(*) FROM users WHERE email = $1", tt.stored); n != 1 {
				t.Errorf("%d accounts stored as %q, want 1", n, tt.stored)
			}

			signedIn, err := f.signIn(t).SignIn(t.Context(), auth.SignInInput{Email: tt.typed, Password: goodPassword})
			if err != nil || signedIn.UserID != completion.UserID {
				t.Errorf("SignIn(%q) = (%v, %v), want the new user %v",
					tt.typed, signedIn.UserID, err, completion.UserID)
			}
		})
	}
}

// signIn returns a password sign-in service on the fixture's database.
func (f *fixture) signIn(t *testing.T) *auth.PasswordSignIn {
	t.Helper()

	signIn, err := auth.NewPasswordSignIn(t.Context(), auth.PasswordSignInConfig{
		DB:       store.NewDB(f.pool),
		Hasher:   f.hasher,
		Throttle: auth.NewThrottle(store.NewDB(f.pool), f.clock),
		Sessions: f.sessions,
		Clock:    f.clock,
	})
	if err != nil {
		t.Fatalf("NewPasswordSignIn: %v", err)
	}

	return signIn
}

func TestIssueSetupLinkRefusesAnEmailThatIsNotAnAdministrator(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	_, _, err := f.links.IssueSetupLink(context.Background(), "user@example.com")
	if !errors.Is(err, accounts.ErrNotAdministrator) {
		t.Fatalf("error = %v, want ErrNotAdministrator", err)
	}

	if events := f.events(t); len(events) != 0 {
		t.Errorf("security events = %+v, want none", events)
	}
}

// An administrator with an account gets no setup link, and asking for one touches neither their password and
// sessions nor a link issued before.
func TestIssueSetupLinkRefusesAnAdministratorWhoAlreadyHasAnAccount(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	_, earlier := f.issue(t, adminEmail)
	id := f.createUser(t, adminEmail)
	f.exec(t, "INSERT INTO password_credentials (user_id, hash, updated_at) VALUES ($1, 'the hash', $2)",
		id, issuedAt())

	if _, _, err := f.sessions.Create(t.Context(), id, auth.ClientInfo{}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	_, url, err := f.links.IssueSetupLink(t.Context(), "ADMIN@example.com")
	if !errors.Is(err, accounts.ErrAccountExists) || url != "" {
		t.Fatalf("IssueSetupLink = (%q, %v), want no URL and ErrAccountExists", url, err)
	}

	if f.storedLink(t, earlier).Revoked {
		t.Error("the refused request revoked the earlier link")
	}

	if n := f.count(t, "SELECT count(*) FROM one_time_links"); n != 1 {
		t.Errorf("%d links, want only the earlier one", n)
	}

	if n := f.count(t, "SELECT count(*) FROM password_credentials WHERE hash = 'the hash'"); n != 1 {
		t.Error("the refused request changed the password")
	}

	if n := f.sessionCount(t); n != 1 {
		t.Errorf("%d sessions, want the one the user had", n)
	}

	if events := f.events(t); len(events) != 1 {
		t.Errorf("security events = %+v, want only that of the earlier link", events)
	}
}

// A completion that commits while a new link is being issued leaves no open link for the account it made.
func TestIssueSetupLinkSeesAnAccountThatACompletionIsMaking(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	_, token := f.issue(t, adminEmail)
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
		"VALUES ($1, $2, 'Existing', 'active', $3)", uuid.NewV7(), adminEmail, issuedAt())
	if err != nil {
		t.Fatalf("creating the account: %v", err)
	}

	issued := make(chan error, 1)

	go func() {
		_, _, issueErr := f.links.IssueSetupLink(context.Background(), adminEmail)
		issued <- issueErr
	}()

	testutil.WaitForLockWait(t, f.pool)

	if err := completing.Commit(t.Context()); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	if err := <-issued; !errors.Is(err, accounts.ErrAccountExists) {
		t.Errorf("IssueSetupLink = %v, want ErrAccountExists", err)
	}

	if n := f.count(t, "SELECT count(*) FROM one_time_links"); n != 1 {
		t.Errorf("%d links, want only the used one", n)
	}
}

func TestConcurrentIssuesLeaveOneOpenLink(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	var done sync.WaitGroup

	for range 6 {
		done.Go(func() {
			if _, _, err := f.links.IssueSetupLink(context.Background(), adminEmail); err != nil {
				t.Errorf("IssueSetupLink: %v", err)
			}
		})
	}

	done.Wait()

	open := f.count(t, "SELECT count(*) FROM one_time_links WHERE used_at IS NULL AND revoked_at IS NULL")
	if open != 1 {
		t.Errorf("%d open links, want 1", open)
	}
}

func TestIssueSetupLinkRevokesTheEarlierOpenLink(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := context.Background()

	_, first := f.issue(t, adminEmail)
	f.clock.Advance(time.Minute)
	second, secondToken := f.issue(t, "ADMIN@example.com")

	hash := sha256.Sum256([]byte(first))

	revokedThen := f.count(t, "SELECT count(*) FROM one_time_links WHERE token_hash = $1 AND revoked_at = $2",
		hash[:], issuedAt().Add(time.Minute))
	if revokedThen != 1 {
		t.Error("the first link is not revoked as of the second issue")
	}

	_, err := f.links.InspectLink(ctx, first)
	requireLinkGone(t, err)

	info, err := f.links.InspectLink(ctx, secondToken)
	if err != nil || info.ID != second.ID {
		t.Errorf("InspectLink(second) = (%+v, %v), want the second link", info, err)
	}

	_, err = f.links.CompleteLink(ctx, completeInput(first))
	requireLinkGone(t, err)
}

func TestIssueSetupLinkLeavesOtherEmailsLinksOpen(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	_, adminToken := f.issue(t, adminEmail)
	f.issue(t, "ops@example.com")

	if _, err := f.links.InspectLink(context.Background(), adminToken); err != nil {
		t.Errorf("InspectLink(first admin's link) = %v, want it still open", err)
	}
}

func TestInspectLinkDescribesAnOpenSetupLink(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	link, token := f.issue(t, adminEmail)
	f.clock.Advance(setupLinkHours*time.Hour - time.Second)

	info, err := f.links.InspectLink(context.Background(), token)
	if err != nil {
		t.Fatalf("InspectLink: %v", err)
	}

	want := accounts.Link{
		ID: link.ID, Purpose: accounts.PurposeSetup, Email: adminEmail, ExpiresAt: link.ExpiresAt,
	}
	if info != want {
		t.Errorf("InspectLink = %+v, want %+v", info, want)
	}
}

func TestInspectLinkRefusesUnknownExpiredAndUsedLinksAlike(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("unknown", func(t *testing.T) {
		t.Parallel()

		f := newFixture(t)

		for _, token := range []string{"", "not-a-token", strings.Repeat("A", 43)} {
			_, err := f.links.InspectLink(ctx, token)
			requireLinkGone(t, err)
		}
	})

	t.Run("expired", func(t *testing.T) {
		t.Parallel()

		f := newFixture(t)
		_, token := f.issue(t, adminEmail)
		f.clock.Advance(setupLinkHours * time.Hour)

		_, err := f.links.InspectLink(ctx, token)
		requireLinkGone(t, err)
	})

	t.Run("used", func(t *testing.T) {
		t.Parallel()

		f := newFixture(t)
		_, token := f.issue(t, adminEmail)

		if _, err := f.links.CompleteLink(ctx, completeInput(token)); err != nil {
			t.Fatalf("CompleteLink: %v", err)
		}

		_, err := f.links.InspectLink(ctx, token)
		requireLinkGone(t, err)
	})

	t.Run("a link of another purpose", func(t *testing.T) {
		t.Parallel()

		f := newFixture(t)
		_, token := f.issue(t, adminEmail)
		f.exec(t, "UPDATE one_time_links SET purpose = 'invite'")

		_, err := f.links.InspectLink(ctx, token)
		requireLinkGone(t, err)

		_, err = f.links.CompleteLink(ctx, completeInput(token))
		requireLinkGone(t, err)
	})

	t.Run("email no longer an administrator", func(t *testing.T) {
		t.Parallel()

		f := newFixture(t)
		_, token := f.issue(t, adminEmail)

		_, err := f.service([]string{"ops@example.com"}).InspectLink(ctx, token)
		requireLinkGone(t, err)
	})
}

func TestCompleteLinkCreatesTheAccountAndPasswordAndUsesTheLink(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := context.Background()
	link, token := f.issue(t, adminEmail)
	f.clock.Advance(time.Hour)
	completedAt := issuedAt().Add(time.Hour)

	completion, err := f.links.CompleteLink(ctx, accounts.CompleteLinkInput{
		Token: token, DisplayName: "\u00a0\u3000Ada Lovelace\u2003\n", Password: goodPassword,
	})
	if err != nil {
		t.Fatalf("CompleteLink: %v", err)
	}

	if completion.UserID == uuid.Nil() {
		t.Errorf("completion = %+v, want the new user", completion)
	}

	f.requireAccount(t, completion.UserID, completedAt)

	wantStored := linkState{
		ID: link.ID, Purpose: "setup", Email: adminEmail, Used: true, CreatedAt: issuedAt(), ExpiresAt: link.ExpiresAt,
	}
	if stored := f.storedLink(t, token); stored != wantStored {
		t.Errorf("stored link = %+v, want %+v", stored, wantStored)
	}

	if n := f.count(t, "SELECT count(*) FROM one_time_links WHERE used_at = $1", completedAt); n != 1 {
		t.Errorf("the link is not used as of %v", completedAt)
	}

	_, err = f.links.CompleteLink(ctx, completeInput(token))
	requireLinkGone(t, err)

	if count := f.userCount(t); count != 1 {
		t.Errorf("users = %d after a second completion, want 1", count)
	}
}

// requireAccount checks that userID is an active account for adminEmail named goodName, created at createdAt
// with goodPassword as its password.
func (f *fixture) requireAccount(t *testing.T, userID uuid.UUID, createdAt time.Time) {
	t.Helper()

	n := f.count(t, "SELECT count(*) FROM users WHERE id = $1 AND email = $2 AND display_name = $3 "+
		"AND status = 'active' AND created_at = $4 AND last_sign_in_at = $4", userID, adminEmail, goodName, createdAt)
	if n != 1 {
		t.Error("no active account with the name and address, created and signed in at completion")
	}

	var hash string

	err := f.pool.QueryRow(context.Background(),
		"SELECT hash FROM password_credentials WHERE user_id = $1 AND updated_at = $2", userID, createdAt).Scan(&hash)
	if err != nil {
		t.Fatalf("reading the password credential: %v", err)
	}

	if ok, err := f.hasher.Verify(t.Context(), goodPassword, hash); err != nil || !ok {
		t.Errorf("Verify(password, stored hash) = (%v, %v), want (true, nil)", ok, err)
	}
}

func TestCompleteLinkRefusesAGoneLinkWithoutCreatingAnAccount(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("unknown", func(t *testing.T) {
		t.Parallel()

		f := newFixture(t)

		_, err := f.links.CompleteLink(ctx, completeInput(strings.Repeat("A", 43)))
		requireLinkGone(t, err)
	})

	t.Run("expired", func(t *testing.T) {
		t.Parallel()

		f := newFixture(t)
		_, token := f.issue(t, adminEmail)
		f.clock.Advance(setupLinkHours * time.Hour)

		_, err := f.links.CompleteLink(ctx, completeInput(token))
		requireLinkGone(t, err)

		if count := f.userCount(t); count != 0 {
			t.Errorf("users = %d, want 0", count)
		}
	})

	t.Run("email no longer an administrator", func(t *testing.T) {
		t.Parallel()

		f := newFixture(t)
		_, token := f.issue(t, adminEmail)

		_, err := f.service([]string{"ops@example.com"}).CompleteLink(ctx, completeInput(token))
		requireLinkGone(t, err)

		if count := f.userCount(t); count != 0 {
			t.Errorf("users = %d, want 0", count)
		}
	})
}

func TestCompleteLinkRefusesAnInvalidDisplayNameAndKeepsTheLinkOpen(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := context.Background()
	_, token := f.issue(t, adminEmail)

	names := map[string]string{
		"empty":               "",
		"only Unicode spaces": " \u00a0\u2003\u3000\t",
		"81 characters":       strings.Repeat("é", 81),
		"control character":   "Ada\x00Lovelace",
		"line break inside":   "Ada\nLovelace",
		"invalid UTF-8":       "Ada \xff",
		"81 ASCII characters": strings.Repeat("a", 81),
	}

	for name, displayName := range names {
		_, err := f.links.CompleteLink(ctx, accounts.CompleteLinkInput{
			Token: token, DisplayName: displayName, Password: goodPassword,
		})
		if !errors.Is(err, accounts.ErrInvalidDisplayName) {
			t.Errorf("%s: error = %v, want ErrInvalidDisplayName", name, err)
		}
	}

	if f.storedLink(t, token).Used || f.userCount(t) != 0 {
		t.Fatal("a refused completion used the link or created a user")
	}

	completion, err := f.links.CompleteLink(ctx, accounts.CompleteLinkInput{
		Token: token, DisplayName: strings.Repeat("é", 80), Password: goodPassword,
	})
	if err != nil {
		t.Fatalf("CompleteLink with an 80-character name: %v", err)
	}

	if f.count(t, "SELECT count(*) FROM users WHERE id = $1 AND display_name = $2",
		completion.UserID, strings.Repeat("é", 80)) != 1 {
		t.Error("the 80-character name is not stored")
	}
}

func TestCompleteLinkRefusesAWeakPasswordAndKeepsTheLinkOpen(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := context.Background()
	_, token := f.issue(t, adminEmail)

	for _, password := range []string{"short", "unbelievable", strings.Repeat("x", 257)} {
		_, err := f.links.CompleteLink(ctx, accounts.CompleteLinkInput{
			Token: token, DisplayName: goodName, Password: password,
		})
		if !errors.Is(err, auth.ErrWeakPassword) {
			t.Errorf("password of %d characters: error = %v, want auth.ErrWeakPassword", len(password), err)
		}
	}

	if f.storedLink(t, token).Used || f.userCount(t) != 0 {
		t.Error("a refused completion used the link or created a user")
	}

	if n := f.signIns(t); n != 0 {
		t.Errorf("%d sign_in_succeeded events after refused completions, want none", n)
	}
}

func TestCompleteLinkReportsAnAccountCreatedMeanwhileAndKeepsTheLinkOpen(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	_, token := f.issue(t, adminEmail)
	f.createUser(t, "Admin@Example.com")

	_, err := f.links.CompleteLink(context.Background(), completeInput(token))
	if !errors.Is(err, accounts.ErrAccountExists) {
		t.Fatalf("error = %v, want ErrAccountExists", err)
	}

	if f.storedLink(t, token).Used || f.userCount(t) != 1 {
		t.Error("the refused completion used the link or created a user")
	}

	if n := f.signIns(t); n != 0 || f.sessionCount(t) != 0 {
		t.Errorf("%d sign_in_succeeded events, %d sessions after a refused completion, want none",
			n, f.sessionCount(t))
	}
}

func TestCompleteLinkSucceedsOnceUnderConcurrentUse(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	_, token := f.issue(t, adminEmail)

	const attempts = 8

	var (
		start   sync.WaitGroup
		done    sync.WaitGroup
		results = make([]error, attempts)
	)

	start.Add(1)

	for i := range attempts {
		done.Go(func() {
			start.Wait()

			_, results[i] = f.links.CompleteLink(context.Background(), completeInput(token))
		})
	}

	start.Done()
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

	if count := f.userCount(t); count != 1 {
		t.Errorf("users = %d, want 1", count)
	}

	if n, sessions := f.signIns(t), f.sessionCount(t); n != 1 || sessions != 1 {
		t.Errorf("%d sign_in_succeeded events and %d sessions, want one of each", n, sessions)
	}
}

// Both completions find the link open and reach the point of using it; only then does either go on.
func TestOfTwoSimultaneousCompletionsTheLoserFindsTheLinkUsed(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	_, token := f.issue(t, adminEmail)

	holder, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	defer func() { _ = holder.Rollback(context.Background()) }()

	if _, err := holder.Exec(t.Context(), "SELECT 1 FROM one_time_links FOR UPDATE"); err != nil {
		t.Fatalf("locking the link: %v", err)
	}

	results := make(chan error, 2)

	for range 2 {
		go func() {
			_, completeErr := f.links.CompleteLink(context.Background(), completeInput(token))
			results <- completeErr
		}()
	}

	f.waitForLockWaits(t, 2)

	if err := holder.Rollback(t.Context()); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}

	if first != nil {
		t.Fatalf("neither completion succeeded: %v", first)
	}

	requireLinkGone(t, second)

	if users, sessions := f.userCount(t), f.sessionCount(t); users != 1 || sessions != 1 {
		t.Errorf("%d users and %d sessions, want one of each", users, sessions)
	}
}

// waitForLockWaits blocks until n statements wait for locks in the fixture's database.
func (f *fixture) waitForLockWaits(t *testing.T, n int) {
	t.Helper()

	deadline := time.Now().Add(30 * time.Second)

	for f.count(t, "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() "+
		"AND wait_event_type = 'Lock'") < n {
		if time.Now().After(deadline) {
			t.Fatalf("%d statements did not wait for a lock in time", n)
		}

		time.Sleep(2 * time.Millisecond)
	}
}

// A completion that fails at its last write leaves nothing behind, and the link stays open.
func TestCompleteLinkStoresAllOrNothing(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	_, token := f.issue(t, adminEmail)
	f.exec(t, "ALTER TABLE security_events ADD CONSTRAINT no_sign_ins CHECK (kind <> 'sign_in_succeeded')")

	if _, err := f.links.CompleteLink(t.Context(), completeInput(token)); err == nil {
		t.Fatal("CompleteLink succeeded though its event cannot be stored")
	}

	if f.storedLink(t, token).Used || f.userCount(t) != 0 || f.sessionCount(t) != 0 {
		t.Error("a failed completion left the link used, an account or a session")
	}
}

func TestCompleteLinkSignsTheUserInAndRecordsTheSignIn(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := context.Background()
	link, token := f.issue(t, adminEmail)
	f.clock.Advance(time.Hour)

	input := completeInput(token)
	input.Client = auth.ClientInfo{UserAgent: "Firefox/140.0", IP: netip.MustParseAddr("192.0.2.5")}

	completion, err := f.links.CompleteLink(ctx, input)
	if err != nil {
		t.Fatalf("CompleteLink: %v", err)
	}

	session, err := f.sessions.Validate(ctx, completion.Token)
	if err != nil {
		t.Fatalf("Validate(the completion's token): %v", err)
	}

	want := completion.Session
	want.UserID, want.UserAgent, want.IP = completion.UserID, "Firefox/140.0", input.Client.IP
	want.CreatedAt = issuedAt().Add(time.Hour)

	if session != want {
		t.Errorf("session = %+v, want %+v: the completion's session, for the new user and client", session, want)
	}

	requireSignInEvent(t, f, completion.UserID, input.Client.IP, link.ID)

	signedInThen := f.count(t, "SELECT count(*) FROM users WHERE id = $1 AND last_sign_in_at = $2",
		completion.UserID, issuedAt().Add(time.Hour))
	if signedInThen != 1 {
		t.Error("completing a link did not record the sign-in time")
	}

	if detail := f.signInDetail(t); strings.Contains(detail, token) {
		t.Error("the sign-in event holds the link token")
	}
}

// signInDetail returns the detail of the one sign_in_succeeded event.
func (f *fixture) signInDetail(t *testing.T) string {
	t.Helper()

	var detail string

	err := f.pool.QueryRow(context.Background(),
		"SELECT detail::text FROM security_events WHERE kind = 'sign_in_succeeded'").Scan(&detail)
	if err != nil {
		t.Fatalf("reading the sign-in event: %v", err)
	}

	return detail
}

// requireSignInEvent checks that the one sign_in_succeeded event names userID as actor and target, comes from ip
// and says the setup link linkID was used.
func requireSignInEvent(t *testing.T, f *fixture, userID uuid.UUID, ip netip.Addr, linkID uuid.UUID) {
	t.Helper()

	var (
		actor, target uuid.UUID
		gotIP         netip.Addr
	)

	err := f.pool.QueryRow(context.Background(), `SELECT actor_user_id, target_user_id, ip FROM security_events
		WHERE kind = 'sign_in_succeeded'`).Scan(&actor, &target, &gotIP)
	if err != nil {
		t.Fatalf("reading the sign-in event: %v", err)
	}

	if actor != userID || target != userID || gotIP != ip {
		t.Errorf("sign-in event = actor %v, target %v, ip %v; want the new user %v from %v",
			actor, target, gotIP, userID, ip)
	}

	wantDetail := `{"method": "setup_link", "link_id": "` + linkID.String() + `"}`
	if detail := f.signInDetail(t); detail != wantDetail {
		t.Errorf("sign-in event detail = %s, want %s", detail, wantDetail)
	}
}

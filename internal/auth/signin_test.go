package auth_test

import (
	"context"
	"errors"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

const (
	adaEmail      = "ada@example.com"
	adaPassword   = "correct horse battery staple"
	wrongPassword = "not the password at all"
)

// The tests in this file prove the password sign-in: one answer and the same work for every failure (001/FR-008),
// the bounded number of records of what anybody can repeat (001/FR-043), and that an attempt which was not checked is
// no failure (001/FR-010).

// attemptedAt is the fake clock time of the sign-ins in these tests.
func attemptedAt() time.Time { return time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC) }

type signInFixture struct {
	pool     *pgxpool.Pool
	clock    *clock.FakeClock
	hasher   *auth.Hasher
	sessions *auth.Sessions
	signIn   *auth.PasswordSignIn
}

// newSignInFixture returns a sign-in service on a fresh database whose hasher uses cheap parameters.
func newSignInFixture(t *testing.T) *signInFixture {
	t.Helper()

	return newSignInFixtureWith(t, fastParams())
}

func newSignInFixtureWith(t *testing.T, params auth.HashParams) *signInFixture {
	t.Helper()

	pool := testutil.MigratedPool(t)
	fakeClock := clock.NewFakeClock(attemptedAt())
	hasher := auth.NewHasher(clock.NewFakeRandom(), params, passwordChecks)
	sessions := auth.NewSessions(auth.SessionsConfig{
		DB: store.NewDB(pool), Clock: fakeClock, Random: clock.NewFakeRandom(), IdleTimeout: idleTimeout,
		AbsoluteTimeout: absoluteTimeout,
	})

	f := &signInFixture{
		pool: pool, clock: fakeClock, hasher: hasher, sessions: sessions,
	}

	return f.replica(t)
}

// replica returns f with a sign-in service of its own on the same database and clock, as another instance has.
func (f *signInFixture) replica(t *testing.T) *signInFixture {
	t.Helper()

	signIn, err := auth.NewPasswordSignIn(t.Context(), auth.PasswordSignInConfig{
		DB:       store.NewDB(f.pool),
		Hasher:   f.hasher,
		Throttle: auth.NewThrottle(store.NewDB(f.pool), f.clock, nil),
		Sessions: f.sessions,
		Clock:    f.clock,
	})
	if err != nil {
		t.Fatalf("NewPasswordSignIn: %v", err)
	}

	replica := *f
	replica.signIn = signIn

	return &replica
}

// disable disables userID, as an administrator's action does.
func (f *signInFixture) disable(t *testing.T, userID uuid.UUID) {
	t.Helper()

	f.exec(t, "UPDATE users SET status = 'disabled' WHERE id = $1", userID)
}

// createUser stores an active user for email, with a password credential hashed by hasher unless password is
// empty.
func (f *signInFixture) createUser(t *testing.T, email, password string, hasher *auth.Hasher) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	createdAt := attemptedAt().Add(-time.Hour)

	f.exec(t, "INSERT INTO users (id, email, display_name, status, created_at) VALUES ($1, $2, 'Test User', "+
		"'active', $3)", id, email, createdAt)

	if password == "" {
		return id
	}

	testutil.RegisterSecret(t, password)

	hash, err := hasher.Hash(t.Context(), password)
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}

	f.exec(t, "INSERT INTO password_credentials (user_id, hash, updated_at) VALUES ($1, $2, $3)", id, hash, createdAt)

	return id
}

// credential returns the stored password hash of userID and when it was stored.
func (f *signInFixture) credential(t *testing.T, userID uuid.UUID) (string, time.Time) {
	t.Helper()

	var (
		hash      string
		updatedAt time.Time
	)

	err := f.pool.QueryRow(context.Background(),
		"SELECT hash, updated_at FROM password_credentials WHERE user_id = $1", userID).Scan(&hash, &updatedAt)
	if err != nil {
		t.Fatalf("reading the password credential: %v", err)
	}

	return hash, updatedAt
}

func (f *signInFixture) attempt(email, password, ip string) (auth.SignInResult, error) {
	return f.attemptIn(context.Background(), email, password, ip)
}

func (f *signInFixture) attemptIn(ctx context.Context, email, password, ip string) (auth.SignInResult, error) {
	client := auth.ClientInfo{UserAgent: firefox}
	if ip != "" {
		client.IP = netip.MustParseAddr(ip)
	}

	return f.signIn.SignIn( //nolint:wrapcheck // compared with the exact sentinel
		ctx, auth.SignInInput{Email: email, Password: password, Client: client},
	)
}

func (f *signInFixture) requireSignedIn(t *testing.T, email, password, ip string) auth.SignInResult {
	t.Helper()

	result, err := f.attempt(email, password, ip)
	if err != nil {
		t.Fatalf("SignIn(%q) = %v, want success", email, err)
	}

	testutil.RegisterSecret(t, result.Token)

	return result
}

func (f *signInFixture) requireThrottled(t *testing.T, email, password, ip string, until time.Time) {
	t.Helper()

	result, err := f.attempt(email, password, ip)

	var throttled *auth.ThrottledError
	if !errors.As(err, &throttled) {
		t.Fatalf("SignIn(%q) = %+v, %v; want an *auth.ThrottledError", email, result, err)
	}

	if !throttled.RetryAt.Equal(until) {
		t.Errorf("RetryAt = %v, want %v", throttled.RetryAt, until)
	}

	if errors.Is(err, auth.ErrInvalidCredentials) {
		t.Error("a throttled sign-in matches auth.ErrInvalidCredentials; the HTTP layer must tell them apart")
	}
}

func (f *signInFixture) failures(t *testing.T, bucket string) int {
	t.Helper()

	var n int

	err := f.pool.QueryRow(context.Background(),
		"SELECT coalesce(max(failures), 0) FROM auth_throttle WHERE bucket = $1", bucket).Scan(&n)
	if err != nil {
		t.Fatalf("reading the failures of %s: %v", bucket, err)
	}

	return n
}

// lastSignIn returns the recorded last sign-in time of userID; the zero time when none is recorded.
func (f *signInFixture) lastSignIn(t *testing.T, userID uuid.UUID) time.Time {
	t.Helper()

	var at *time.Time

	err := f.pool.QueryRow(context.Background(), "SELECT last_sign_in_at FROM users WHERE id = $1", userID).Scan(&at)
	if err != nil {
		t.Fatalf("reading the last sign-in: %v", err)
	}

	if at == nil {
		return time.Time{}
	}

	return *at
}

// requireNoSignIn fails unless the failed attempt left no session and recorded no sign-in time for userID.
func (f *signInFixture) requireNoSignIn(t *testing.T, userID uuid.UUID) {
	t.Helper()

	if n := f.sessionCount(t); n != 0 {
		t.Errorf("%d sessions exist after a failed sign-in, want 0", n)
	}

	if userID != uuid.Nil() {
		if at := f.lastSignIn(t, userID); !at.IsZero() {
			t.Errorf("last_sign_in_at = %v after a failed sign-in, want none", at)
		}
	}
}

func (f *signInFixture) sessionCount(t *testing.T) int {
	t.Helper()

	var n int
	if err := f.pool.QueryRow(context.Background(), "SELECT count(*) FROM sessions").Scan(&n); err != nil {
		t.Fatalf("counting sessions: %v", err)
	}

	return n
}

// signInEvent is a security_events row as these tests read it back; the nullable columns are empty when NULL.
type signInEvent struct {
	Kind          string
	Actor, Target uuid.UUID
	TargetEmail   string
	IP            string
	OccurredAt    time.Time
	Detail        string
}

func (f *signInFixture) events(t *testing.T) []signInEvent {
	t.Helper()

	rows, err := f.pool.Query(context.Background(), `
		SELECT kind, coalesce(actor_user_id, '00000000-0000-0000-0000-000000000000'),
			coalesce(target_user_id, '00000000-0000-0000-0000-000000000000'), coalesce(target_email, ''),
			coalesce(host(ip), ''), occurred_at AT TIME ZONE 'UTC', detail::text
		FROM security_events ORDER BY occurred_at, id`)
	if err != nil {
		t.Fatalf("reading security events: %v", err)
	}

	events, err := pgx.CollectRows(rows, pgx.RowToStructByPos[signInEvent])
	if err != nil {
		t.Fatalf("reading security events: %v", err)
	}

	return events
}

func (f *signInFixture) lastEvent(t *testing.T) signInEvent {
	t.Helper()

	events := f.events(t)
	if len(events) == 0 {
		t.Fatal("no security event was recorded")
	}

	return events[len(events)-1]
}

func TestSignInWithTheRightPasswordSignsTheUserIn(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	ada := f.createUser(t, adaEmail, adaPassword, f.hasher)

	result := f.requireSignedIn(t, adaEmail, adaPassword, "192.0.2.7")

	if result.UserID != ada || result.Session.UserID != ada {
		t.Errorf("signed in user = %v (session %v), want %v", result.UserID, result.Session.UserID, ada)
	}

	session, err := f.sessions.Validate(context.Background(), result.Token)
	if err != nil || session.ID != result.Session.ID {
		t.Fatalf("Validate(token) = %+v, %v; want session %v", session, err, result.Session.ID)
	}

	if session.UserAgent != firefox || session.IP != netip.MustParseAddr("192.0.2.7") {
		t.Errorf("session client = %q, %v; want %q, 192.0.2.7", session.UserAgent, session.IP, firefox)
	}

	requireSameTime(t, "last_sign_in_at", f.lastSignIn(t, ada), attemptedAt())

	want := signInEvent{
		Kind: "sign_in_succeeded", Actor: ada, Target: ada, IP: "192.0.2.7", OccurredAt: attemptedAt(),
		Detail: `{"method": "password"}`,
	}
	if events := f.events(t); len(events) != 1 || events[0] != want {
		t.Errorf("security events = %+v, want only %+v", events, want)
	}
}

func TestSignInMatchesTheEmailIgnoringCaseAndSurroundingSpace(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	ada := f.createUser(t, adaEmail, adaPassword, f.hasher)

	if result := f.requireSignedIn(t, "  Ada@Example.COM ", adaPassword, "192.0.2.7"); result.UserID != ada {
		t.Errorf("signed in user = %v, want %v", result.UserID, ada)
	}
}

func TestSignInFailsIdenticallyWhateverWentWrong(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		email, password string
		// prepare creates the account the attempt names, if any, and returns its ID.
		prepare func(t *testing.T, f *signInFixture) uuid.UUID
		reason  string
	}{
		"wrong password": {
			email: adaEmail, password: wrongPassword, reason: "wrong_password",
			prepare: func(t *testing.T, f *signInFixture) uuid.UUID {
				t.Helper()

				return f.createUser(t, adaEmail, adaPassword, f.hasher)
			},
		},
		"unknown email": {
			email: "nobody@example.com", password: adaPassword, reason: "unknown_email",
			prepare: func(t *testing.T, f *signInFixture) uuid.UUID {
				t.Helper()

				f.createUser(t, adaEmail, adaPassword, f.hasher)

				return uuid.Nil()
			},
		},
		"account without a password": {
			email: adaEmail, password: adaPassword, reason: "no_password",
			prepare: func(t *testing.T, f *signInFixture) uuid.UUID {
				t.Helper()

				return f.createUser(t, adaEmail, "", f.hasher)
			},
		},
		"disabled account with the right password": {
			email: adaEmail, password: adaPassword, reason: "account_disabled",
			prepare: func(t *testing.T, f *signInFixture) uuid.UUID {
				t.Helper()

				ada := f.createUser(t, adaEmail, adaPassword, f.hasher)

				f.disable(t, ada)

				return ada
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newSignInFixture(t)
			target := tc.prepare(t, f)

			result, err := f.attempt(tc.email, tc.password, "192.0.2.7")

			// The very same error value, so neither its type nor its message can tell the cases apart.
			if err != auth.ErrInvalidCredentials { //nolint:errorlint // the exact sentinel
				t.Fatalf("SignIn = %+v, %v; want exactly auth.ErrInvalidCredentials", result, err)
			}

			if result != (auth.SignInResult{}) {
				t.Errorf("a failed sign-in returned %+v", result)
			}

			f.requireNoSignIn(t, target)

			if a, s := f.failures(t, auth.AccountBucket(tc.email)), f.failures(t, "ip:192.0.2.7"); a != 1 || s != 1 {
				t.Errorf("failures counted = %d (account), %d (source); want 1 and 1", a, s)
			}

			want := signInEvent{
				Kind: "sign_in_failed", Target: target, IP: "192.0.2.7", OccurredAt: attemptedAt(),
				Detail: `{"method": "password", "reason": "` + tc.reason + `"}`,
			}
			if target == uuid.Nil() {
				want.TargetEmail = tc.email
			}

			if events := f.events(t); len(events) != 1 || events[0] != want {
				t.Errorf("security events = %+v, want only %+v", events, want)
			}
		})
	}
}

func TestSignInNeverRecordsThePassword(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	f.createUser(t, adaEmail, adaPassword, f.hasher)

	_, _ = f.attempt(adaEmail, wrongPassword, "192.0.2.7")
	_, _ = f.attempt("nobody@example.com", wrongPassword, "192.0.2.7")
	f.requireSignedIn(t, adaEmail, adaPassword, "192.0.2.7")

	var leaks int

	err := f.pool.QueryRow(context.Background(), `
		SELECT count(*) FROM security_events
		WHERE concat_ws(' ', detail::text, target_email) LIKE '%' || $1 || '%'
			OR concat_ws(' ', detail::text, target_email) LIKE '%' || $2 || '%'
			OR detail::text LIKE '%argon2id%'`, adaPassword, wrongPassword).Scan(&leaks)
	if err != nil {
		t.Fatalf("searching the security events: %v", err)
	}

	if leaks != 0 {
		t.Errorf("%d security events contain a password or a hash", leaks)
	}
}

func TestSignInDummyHashCostsWhatARealHashCosts(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)

	rehash, err := f.hasher.NeedsRehash(auth.DummyHash(f.signIn))
	if err != nil || rehash {
		t.Errorf("NeedsRehash(dummy hash) = %v, %v; want a hash made with the hasher's own parameters", rehash, err)
	}
}

// TestSignInComputesAHashForEveryKindOfFailure checks that the time taken does not tell the failures apart: an attempt
// costs one argon2id verification also when there is no account or no password to check. It compares against a
// verification timed alone and allows half of it, so scheduling noise cannot fail it; without the verification the
// attempt costs only a few database round trips. It does not run in parallel, so the other tests of the package do not
// compete for the CPU while it measures.
func TestSignInComputesAHashForEveryKindOfFailure(t *testing.T) {
	params := auth.HashParams{Memory: 32 * 1024, Iterations: 2, Parallelism: 1, SaltLength: 16, KeyLength: 32}
	f := newSignInFixtureWith(t, params)
	f.createUser(t, adaEmail, adaPassword, f.hasher)
	f.createUser(t, "nopassword@example.com", "", f.hasher)
	f.disable(t, f.createUser(t, "disabled@example.com", adaPassword, f.hasher))

	encoded, err := f.hasher.Hash(t.Context(), adaPassword)
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}

	verification := time.Duration(1<<63 - 1)

	for range 3 {
		start := time.Now()

		if _, err = f.hasher.Verify(t.Context(), wrongPassword, encoded); err != nil {
			t.Fatalf("Verify: %v", err)
		}

		verification = min(verification, time.Since(start))
	}

	for name, input := range map[string][2]string{
		"unknown address":          {"nobody@example.com", wrongPassword},
		"account without password": {"nopassword@example.com", wrongPassword},
		"disabled account":         {"disabled@example.com", adaPassword},
		"wrong password":           {adaEmail, wrongPassword},
	} {
		start := time.Now()
		_, err = f.attempt(input[0], input[1], "192.0.2.7")
		elapsed := time.Since(start)

		if !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Fatalf("SignIn (%s) = %v, want auth.ErrInvalidCredentials", name, err)
		}

		if elapsed < verification/2 {
			t.Errorf("SignIn (%s) took %v, less than half of one verification (%v): no hash was computed",
				name, elapsed, verification)
		}
	}
}

func TestSignInIsThrottledPerAccount(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	ada := f.createUser(t, adaEmail, adaPassword, f.hasher)

	// Five failures from five sources block the account, but none of the sources.
	for i, ip := range []string{"192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.4", "192.0.2.5"} {
		if _, err := f.attempt(adaEmail, wrongPassword, ip); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Fatalf("failure %d = %v, want auth.ErrInvalidCredentials", i+1, err)
		}
	}

	// Even the right password is refused while the block lasts, without being checked or counted.
	f.requireThrottled(t, " ADA@example.com", adaPassword, "198.51.100.1", attemptedAt().Add(time.Minute))

	if n := f.failures(t, auth.AccountBucket(adaEmail)); n != 5 {
		t.Errorf("account failures = %d after a throttled attempt, want 5", n)
	}

	if n := f.sessionCount(t); n != 0 {
		t.Errorf("%d sessions exist after a throttled attempt, want 0", n)
	}

	want := signInEvent{
		Kind: "sign_in_failed", Target: ada, IP: "198.51.100.1", OccurredAt: attemptedAt(),
		Detail: `{"method": "password", "reason": "throttled"}`,
	}
	if got := f.lastEvent(t); got != want {
		t.Errorf("last security event = %+v, want %+v", got, want)
	}

	// Once the block has passed, the right password signs in and clears the account's count, but not the count of
	// the source it came from.
	f.clock.Advance(time.Minute)
	f.requireSignedIn(t, adaEmail, adaPassword, "192.0.2.5")

	if a, s := f.failures(t, auth.AccountBucket(adaEmail)), f.failures(t, "ip:192.0.2.5"); a != 0 || s != 1 {
		t.Errorf("failures after the sign-in = %d (account), %d (source); want 0 and 1", a, s)
	}
}

// failFromSource makes n failed sign-ins from ip, each for another unknown address, so that only the source's count
// reaches n.
func (f *signInFixture) failFromSource(t *testing.T, n int, ip string) {
	t.Helper()

	for i := range n {
		email := "guess" + strconv.Itoa(i) + "@example.com"
		if _, err := f.attempt(email, wrongPassword, ip); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Fatalf("SignIn(%q) = %v, want auth.ErrInvalidCredentials", email, err)
		}
	}
}

// The people behind one address share its source bucket: a few failures of some of them must not keep the others
// out, as five would if the source blocked at the account's count.
func TestSignInFailuresOfOthersBehindTheSameAddressDoNotLockAUserOut(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	f.createUser(t, adaEmail, adaPassword, f.hasher)

	f.failFromSource(t, 10, "203.0.113.9")

	f.requireSignedIn(t, adaEmail, adaPassword, "203.0.113.9")
}

func TestSignInIsThrottledPerSource(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	f.createUser(t, adaEmail, adaPassword, f.hasher)

	f.failFromSource(t, 50, "203.0.113.9")

	f.requireThrottled(t, "unknown@example.com", adaPassword, "203.0.113.9", attemptedAt().Add(time.Minute))

	want := signInEvent{
		Kind: "sign_in_failed", TargetEmail: "unknown@example.com", IP: "203.0.113.9", OccurredAt: attemptedAt(),
		Detail: `{"method": "password", "reason": "throttled"}`,
	}

	if got := f.lastEvent(t); got != want {
		t.Errorf("last security event = %+v, want %+v", got, want)
	}

	// Every account is refused from the blocked source; the block's refusal is recorded once.
	f.requireThrottled(t, adaEmail, adaPassword, "203.0.113.9", attemptedAt().Add(time.Minute))

	if got := f.lastEvent(t); got != want {
		t.Errorf("last security event after a second refusal = %+v, want still %+v", got, want)
	}

	// Another source is not affected.
	f.requireSignedIn(t, adaEmail, adaPassword, "203.0.113.10")
}

// A subscriber holds a whole /64 network, so the failures of its addresses share one source: fifty guesses from fifty
// addresses of one network block every address of it, while the neighbouring network is not affected.
func TestSignInIsThrottledPerIPv6Network(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	f.createUser(t, adaEmail, adaPassword, f.hasher)

	for i := range 50 {
		email := "guess" + strconv.Itoa(i) + "@example.com"
		ip := "2001:db8:1:2::" + strconv.FormatInt(int64(i+1), 16)

		if _, err := f.attempt(email, wrongPassword, ip); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Fatalf("SignIn(%q) from %s = %v, want auth.ErrInvalidCredentials", email, ip, err)
		}
	}

	if n := f.failures(t, "ip:2001:db8:1:2::/64"); n != 50 {
		t.Errorf("failures of the /64 network = %d, want 50", n)
	}

	f.requireThrottled(t, adaEmail, adaPassword, "2001:db8:1:2:ffff::1", attemptedAt().Add(time.Minute))
	f.requireSignedIn(t, adaEmail, adaPassword, "2001:db8:1:3::1")
}

// A bot that keeps trying while it is blocked must not fill the security events: each block records its first
// refusal only, whichever instance refuses, and the HTTP layer counts every refusal in auth_sign_in_total.
func TestSignInRecordsTheFirstRefusalOfEachBlockOnly(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	f.createUser(t, adaEmail, adaPassword, f.hasher)

	for _, ip := range []string{"192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.4", "192.0.2.5"} {
		if _, err := f.attempt(adaEmail, wrongPassword, ip); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Fatalf("SignIn from %s = %v, want auth.ErrInvalidCredentials", ip, err)
		}
	}

	firstBlock := attemptedAt().Add(time.Minute)
	f.requireThrottled(t, adaEmail, adaPassword, "198.51.100.1", firstBlock)
	f.requireThrottled(t, " Ada@Example.com", wrongPassword, "198.51.100.2", firstBlock)
	f.replica(t).requireThrottled(t, adaEmail, adaPassword, "198.51.100.1", firstBlock)

	if n := f.failedEvents(t, "throttled"); n != 1 {
		t.Errorf("throttled sign_in_failed events in one block = %d, want 1", n)
	}

	// The next block records its first refusal again.
	f.clock.Advance(time.Minute)

	if _, err := f.attempt(adaEmail, wrongPassword, "192.0.2.6"); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("SignIn after the block = %v, want auth.ErrInvalidCredentials", err)
	}

	secondBlock := f.clock.Now().Add(2 * time.Minute)
	f.requireThrottled(t, adaEmail, adaPassword, "198.51.100.1", secondBlock)
	f.requireThrottled(t, adaEmail, adaPassword, "198.51.100.1", secondBlock)

	if n := f.failedEvents(t, "throttled"); n != 2 {
		t.Errorf("throttled sign_in_failed events in two blocks = %d, want 2", n)
	}
}

// failInto makes failed attempts for ada, one from each of ips, the last of which blocks the account until until.
func (f *signInFixture) failInto(t *testing.T, until time.Time, ips ...string) {
	t.Helper()

	for _, ip := range ips {
		if _, err := f.attempt(adaEmail, wrongPassword, ip); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Fatalf("SignIn from %s = %v, want auth.ErrInvalidCredentials", ip, err)
		}
	}

	var blockedUntil time.Time

	err := f.pool.QueryRow(context.Background(), "SELECT blocked_until FROM auth_throttle WHERE bucket = $1",
		auth.AccountBucket(adaEmail)).Scan(&blockedUntil)
	if err != nil || !blockedUntil.Equal(until) {
		t.Fatalf("blocked_until = %v, %v; want %v", blockedUntil, err, until)
	}
}

// A right password given once a block has ended blocks the account again while it is checked, as the attempt is counted
// first, and a refusal in that moment is recorded for a long block. The sign-in then clears the block, and those that
// follow start short again: they end before the one that was recorded, and each must still record its first refusal.
func TestSignInRecordsTheShorterBlocksThatFollowASuccessfulSignIn(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	ctx := context.Background()
	ada := f.createUser(t, adaEmail, adaPassword, f.hasher)

	firstFailures := []string{"192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.4", "192.0.2.5"}

	// Eight failures, each made once the block before it has ended, leave the next one a block of 15 minutes.
	f.failInto(t, attemptedAt().Add(time.Minute), firstFailures...)

	for _, block := range []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute} {
		f.clock.Advance(block)
		f.failInto(t, f.clock.Now().Add(2*block), "192.0.2.6")
	}

	f.clock.Advance(8 * time.Minute)

	// Holds ada's row, so her sign-in waits once it is counted and its password checked. The lock still lets the event
	// of a refusal refer to the row.
	holder, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = holder.Rollback(ctx) })

	if _, err = holder.Exec(ctx, "SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE", ada); err != nil {
		t.Fatalf("locking ada: %v", err)
	}

	var (
		signInErr error
		wg        sync.WaitGroup
	)

	wg.Go(func() { _, signInErr = f.attempt(adaEmail, adaPassword, "192.0.2.7") })

	testutil.AwaitLockWaiters(t, f.pool, 1)
	f.requireThrottled(t, adaEmail, wrongPassword, "198.51.100.1", f.clock.Now().Add(15*time.Minute))

	if err = holder.Rollback(ctx); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	wg.Wait()

	if signInErr != nil {
		t.Fatalf("SignIn with the right password = %v, want success", signInErr)
	}

	if n := f.failedEvents(t, "throttled"); n != 1 {
		t.Fatalf("throttled sign_in_failed events during the sign-in = %d, want 1", n)
	}

	// The next three blocks all end before the 15 minutes that were recorded.
	failures := firstFailures

	for i, block := range []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute} {
		until := f.clock.Now().Add(block)
		f.failInto(t, until, failures...)
		f.requireThrottled(t, adaEmail, wrongPassword, "198.51.100.1", until)
		f.requireThrottled(t, adaEmail, wrongPassword, "198.51.100.1", until)

		if got, want := f.failedEvents(t, "throttled"), i+2; got != want {
			t.Errorf("throttled sign_in_failed events after block %d = %d, want %d", i+1, got, want)
		}

		f.clock.Advance(block)

		failures = []string{"192.0.2.6"}
	}
}

// An account that is deleted while its right password is checked is refused like one that never existed.
func TestSignInIsRefusedWhenTheAccountIsDeletedMeanwhile(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	ctx := context.Background()
	ada := f.createUser(t, adaEmail, adaPassword, f.hasher)

	deletion, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = deletion.Rollback(ctx) })

	if _, err = deletion.Exec(ctx, "DELETE FROM users WHERE id = $1", ada); err != nil {
		t.Fatalf("deleting ada: %v", err)
	}

	var (
		signInErr error
		wg        sync.WaitGroup
	)

	wg.Go(func() { _, signInErr = f.attempt(adaEmail, adaPassword, "192.0.2.7") })
	testutil.AwaitLockWaiters(t, f.pool, 1)

	if err = deletion.Commit(ctx); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	wg.Wait()

	if !errors.Is(signInErr, auth.ErrInvalidCredentials) {
		t.Errorf("SignIn = %v, want auth.ErrInvalidCredentials", signInErr)
	}

	if n := f.failedEvents(t, "account_disabled"); n != 1 {
		t.Errorf("account_disabled sign_in_failed events = %d, want 1", n)
	}
}

// An attempt can be refused by the block of its account and that of its source at once. It is recorded when either
// block has no event yet, and then counts for both.
func TestSignInRecordsARefusalByTwoBlocksWhenEitherIsNew(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	f.createUser(t, adaEmail, adaPassword, f.hasher)

	until := attemptedAt().Add(time.Minute)

	f.failInto(t, until, "192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.4", "192.0.2.5")
	f.failFromSource(t, 50, "203.0.113.9")

	for _, step := range []struct {
		name, email, ip string
		want            int
	}{
		{"the account's block", adaEmail, "198.51.100.1", 1},
		{"both blocks, the source's new", adaEmail, "203.0.113.9", 2},
		{"both blocks again", adaEmail, "203.0.113.9", 2},
		{"the source's block", "nobody@example.com", "203.0.113.9", 2},
	} {
		f.requireThrottled(t, step.email, wrongPassword, step.ip, until)

		if got := f.failedEvents(t, "throttled"); got != step.want {
			t.Errorf("throttled sign_in_failed events after a refusal by %s = %d, want %d", step.name, got, step.want)
		}
	}
}

// failedEvents counts the sign_in_failed events with reason.
func (f *signInFixture) failedEvents(t *testing.T, reason string) int {
	t.Helper()

	n := 0

	for _, event := range f.eventsOf(t, "sign_in_failed") {
		if strings.Contains(event.Detail, `"reason": "`+reason+`"`) {
			n++
		}
	}

	return n
}

// A refusal whose event cannot be written must not count as recorded: the attempt fails with the error, and the next
// refused attempt of the same block writes the event.
func TestARefusalIsRecordedByTheNextAttemptWhenItsEventCouldNotBeWritten(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	f.createUser(t, adaEmail, adaPassword, f.hasher)
	f.failInto(t, attemptedAt().Add(time.Minute), "192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.4", "192.0.2.5")

	f.exec(t, "ALTER TABLE security_events RENAME TO hidden_events")

	_, err := f.attempt(adaEmail, adaPassword, "192.0.2.7")
	if _, refused := errors.AsType[*auth.ThrottledError](err); err == nil || refused {
		t.Errorf("SignIn while its event cannot be written = %v, want the error of writing it", err)
	}

	f.exec(t, "ALTER TABLE hidden_events RENAME TO security_events")

	f.requireThrottled(t, adaEmail, adaPassword, "192.0.2.7", attemptedAt().Add(time.Minute))

	if n := f.failedEvents(t, "throttled"); n != 1 {
		t.Errorf("throttled sign_in_failed events = %d, want 1", n)
	}
}

func (f *signInFixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()

	if _, err := f.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func TestSignInWithoutAClientAddressCountsAgainstTheAccountOnly(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	ada := f.createUser(t, adaEmail, adaPassword, f.hasher)

	if _, err := f.attempt(adaEmail, wrongPassword, ""); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("SignIn = %v, want auth.ErrInvalidCredentials", err)
	}

	var buckets []string

	rows, err := f.pool.Query(context.Background(), "SELECT bucket FROM auth_throttle ORDER BY bucket")
	if err == nil {
		buckets, err = pgx.CollectRows(rows, pgx.RowTo[string])
	}

	if err != nil {
		t.Fatalf("reading the throttle buckets: %v", err)
	}

	if len(buckets) != 1 || buckets[0] != auth.AccountBucket(adaEmail) {
		t.Errorf("throttle buckets = %v, want only %s", buckets, auth.AccountBucket(adaEmail))
	}

	f.requireSignedIn(t, adaEmail, adaPassword, "")

	want := signInEvent{
		Kind: "sign_in_succeeded", Actor: ada, Target: ada, OccurredAt: attemptedAt(),
		Detail: `{"method": "password"}`,
	}
	if got := f.lastEvent(t); got != want {
		t.Errorf("last security event = %+v, want %+v", got, want)
	}
}

func TestSignInRehashesAPasswordHashedWithOtherParameters(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	older := fastParams()
	older.Iterations = 2
	ada := f.createUser(
		t,
		adaEmail,
		adaPassword,
		auth.NewHasher(clock.NewFakeRandom(), older, passwordChecks),
	)
	f.clock.Advance(time.Hour)

	f.requireSignedIn(t, adaEmail, adaPassword, "192.0.2.7")

	hash, updatedAt := f.credential(t, ada)

	if rehash, err := f.hasher.NeedsRehash(hash); rehash || err != nil {
		t.Errorf("NeedsRehash(stored hash) = %v, %v after the sign-in; want it rehashed with the current parameters",
			rehash, err)
	}

	if ok, err := f.hasher.Verify(t.Context(), adaPassword, hash); !ok || err != nil {
		t.Errorf("Verify(password, rehashed) = %v, %v; want true", ok, err)
	}

	requireSameTime(t, "updated_at", updatedAt, attemptedAt().Add(time.Hour))

	// The next sign-in finds the hash current and leaves it as it is.
	f.clock.Advance(time.Hour)
	f.requireSignedIn(t, adaEmail, adaPassword, "192.0.2.7")

	if again, at := f.credential(t, ada); again != hash || !at.Equal(updatedAt) {
		t.Errorf("a current hash was rewritten: %q at %v, was %q at %v", again, at, hash, updatedAt)
	}
}

// TestSignInCapsConcurrentAttempts fires many attempts at once: however they interleave, no more than the failures
// that start blocking may reach the password check: five per account, fifty per source.
func TestSignInCapsConcurrentAttempts(t *testing.T) {
	t.Parallel()

	type load struct {
		workers, checked int
		attempt          func(i int) (email, ip string)
	}

	for name, tt := range map[string]load{
		"one account from many sources": {workers: 20, checked: 5, attempt: func(i int) (string, string) {
			return adaEmail, netip.AddrFrom4([4]byte{192, 0, 2, byte(i + 1)}).String()
		}},
		"many accounts from one source": {workers: 70, checked: 50, attempt: func(i int) (string, string) {
			return "user" + strconv.Itoa(i) + "@example.com", "203.0.113.9"
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// A verification slow enough that the attempts overlap while their passwords are checked.
			f := newSignInFixtureWith(t, auth.HashParams{
				Memory: 4 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32,
			})
			f.createUser(t, adaEmail, adaPassword, f.hasher)

			start := make(chan struct{})
			results := make(chan error, tt.workers)

			var wg sync.WaitGroup

			for i := range tt.workers {
				email, ip := tt.attempt(i)

				wg.Go(func() {
					<-start

					_, err := f.attempt(email, wrongPassword, ip)
					results <- err
				})
			}

			close(start)
			wg.Wait()
			close(results)

			checked, throttled := 0, 0

			for err := range results {
				var throttledErr *auth.ThrottledError

				switch {
				case errors.Is(err, auth.ErrInvalidCredentials):
					checked++
				case errors.As(err, &throttledErr):
					throttled++
				default:
					t.Fatalf("SignIn = %v, want auth.ErrInvalidCredentials or an *auth.ThrottledError", err)
				}
			}

			if checked != tt.checked || throttled != tt.workers-tt.checked {
				t.Errorf("%d attempts checked and %d throttled, want %d and %d", checked, throttled, tt.checked,
					tt.workers-tt.checked)
			}
		})
	}
}

func TestSignInSuccessesDoNotCountAgainstTheSource(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	f.createUser(t, adaEmail, adaPassword, f.hasher)

	for _, email := range []string{"a@example.com", "b@example.com", "c@example.com", "d@example.com"} {
		if _, err := f.attempt(email, wrongPassword, "203.0.113.9"); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Fatalf("SignIn(%q) = %v, want auth.ErrInvalidCredentials", email, err)
		}
	}

	// Forty-nine failures leave room for one more attempt; successes take none of it.
	f.failFromSource(t, 45, "203.0.113.9")

	for range 3 {
		f.requireSignedIn(t, adaEmail, adaPassword, "203.0.113.9")
	}

	if n := f.failures(t, "ip:203.0.113.9"); n != 49 {
		t.Errorf("source failures after the sign-ins = %d, want 49", n)
	}
}

func TestSignInRefusesUnacceptableInputUnchecked(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	f.createUser(t, adaEmail, adaPassword, f.hasher)

	longEmail := strings.Repeat("a", 243) + "@example.com" // 255 characters, one over the API's limit.

	for name, input := range map[string][2]string{
		"long email":         {longEmail, adaPassword},
		"long password":      {adaEmail, strings.Repeat("é", 257)},
		"email with NUL":     {"ada\x00@example.com", adaPassword},
		"email not in UTF-8": {"ada\xff@example.com", adaPassword},
	} {
		_, err := f.attempt(input[0], input[1], "192.0.2.7")
		if err != auth.ErrInvalidCredentials { //nolint:errorlint // the exact sentinel
			t.Errorf("SignIn with a %s = %v, want exactly auth.ErrInvalidCredentials", name, err)
		}
	}

	var rows int

	err := f.pool.QueryRow(context.Background(),
		"SELECT (SELECT count(*) FROM auth_throttle) + (SELECT count(*) FROM security_events)").Scan(&rows)
	if err != nil {
		t.Fatalf("counting throttle rows and events: %v", err)
	}

	if rows != 0 {
		t.Errorf("unacceptable input left %d throttle rows and events, want none", rows)
	}

	// At the limits, the attempt is checked as usual.
	if _, err = f.attempt(longEmail[1:], strings.Repeat("é", 256), "192.0.2.7"); !errors.Is(err,
		auth.ErrInvalidCredentials) {
		t.Fatalf("SignIn at the limits = %v, want auth.ErrInvalidCredentials", err)
	}

	if n := f.failures(t, auth.AccountBucket(longEmail[1:])); n != 1 {
		t.Errorf("failures of a 254-character email = %d, want 1", n)
	}
}

// eventsOf returns the security events of kind, oldest first.
func (f *signInFixture) eventsOf(t *testing.T, kind string) []signInEvent {
	t.Helper()

	var events []signInEvent

	for _, event := range f.events(t) {
		if event.Kind == kind {
			events = append(events, event)
		}
	}

	return events
}

// Two spellings of one address must share one count and name one account, also where letters are not ASCII and the
// database could lower-case them differently from the service.
func TestSignInTreatsEverySpellingOfAnAddressAlike(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct{ stored, typed string }{
		{"jörg@example.com", " JÖRG@Example.com"},
		{"ivy@example.com", "İVY@example.com"},
		{"Zoë@example.com", "zoË@EXAMPLE.COM"},
		// PostgreSQL leaves the circled capital as it is.
		{"ⓐda@example.com", "Ⓐda@example.com"},
	} {
		t.Run(tt.stored, func(t *testing.T) {
			t.Parallel()

			f := newSignInFixture(t)
			user := f.createUser(t, tt.stored, adaPassword, f.hasher)

			if _, err := f.attempt(tt.typed, wrongPassword, "192.0.2.7"); !errors.Is(err, auth.ErrInvalidCredentials) {
				t.Fatalf("SignIn(%q) = %v, want auth.ErrInvalidCredentials", tt.typed, err)
			}

			if n := f.failures(t, auth.AccountBucket(tt.stored)); n != 1 {
				t.Errorf("failures of %s after %s = %d, want 1", tt.stored, tt.typed, n)
			}

			if result := f.requireSignedIn(t, tt.typed, adaPassword, "192.0.2.7"); result.UserID != user {
				t.Errorf("signed in user = %v, want %v", result.UserID, user)
			}
		})
	}
}

// requireUnchecked fails unless the attempt left no trace: nothing counted, recorded or signed in.
func (f *signInFixture) requireUnchecked(t *testing.T, userID uuid.UUID, email string) {
	t.Helper()

	f.requireNoSignIn(t, userID)

	if a, s := f.failures(t, auth.AccountBucket(email)), f.failures(t, "ip:192.0.2.7"); a != 0 || s != 0 {
		t.Errorf("failures counted = %d (account), %d (source); want none", a, s)
	}

	if events := f.events(t); len(events) != 0 {
		t.Errorf("security events = %+v, want none", events)
	}
}

// With every place to compute a hash taken, no attempt gets a turn, whatever it names. That is no failure.
func TestSignInThatGetsNoTurnIsNoFailure(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	ada := f.createUser(t, adaEmail, adaPassword, f.hasher)

	release := auth.TakeEveryPlace(f.hasher)
	defer release()

	var wg sync.WaitGroup

	for _, email := range []string{adaEmail, "nobody@example.com"} {
		wg.Go(func() {
			if _, err := f.attempt(email, adaPassword, "192.0.2.7"); !errors.Is(err, auth.ErrBusy) {
				t.Errorf("SignIn(%q) with no turn to be had = %v, want auth.ErrBusy", email, err)
			}
		})
	}

	wg.Wait()

	f.requireUnchecked(t, ada, adaEmail)
}

// A client that goes away while its password waits for a turn has not failed.
func TestSignInCancelledWhileItWaitsForATurnIsNoFailure(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	ada := f.createUser(t, adaEmail, adaPassword, f.hasher)

	release := auth.TakeEveryPlace(f.hasher)
	defer release()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	result := make(chan error, 1)

	go func() {
		_, err := f.attemptIn(ctx, adaEmail, adaPassword, "192.0.2.7")
		result <- err
	}()

	for f.failures(t, auth.AccountBucket(adaEmail)) == 0 {
		select {
		case err := <-result:
			t.Fatalf("SignIn returned %v before it was counted", err)
		case <-time.After(10 * time.Millisecond):
		}
	}

	cancel()

	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Errorf("SignIn = %v, want context.Canceled", err)
	}

	f.requireUnchecked(t, ada, adaEmail)
}

// When the throttle cannot be written, an attempt that got no turn, or whose client went away, stays counted. The
// error says so besides what kept the attempt from being decided, so that it is not mistaken for a harmless one.
func TestSignInSaysWhenAnUndecidedAttemptStaysCounted(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	f.createUser(t, adaEmail, adaPassword, f.hasher)
	// Counting an attempt goes on working; taking one back does not.
	f.exec(t, `CREATE FUNCTION refuse_take_back() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF TG_OP = 'DELETE' OR NEW.failures < OLD.failures THEN
				RAISE EXCEPTION 'taking back is broken';
			END IF;
			RETURN NEW;
		END $$`)
	f.exec(t, "CREATE TRIGGER refuse_take_back BEFORE UPDATE OR DELETE ON auth_throttle "+
		"FOR EACH ROW EXECUTE FUNCTION refuse_take_back()")

	release := auth.TakeEveryPlace(f.hasher)
	defer release()

	_, err := f.attempt(adaEmail, adaPassword, "192.0.2.7")
	if !errors.Is(err, auth.ErrBusy) || !errors.Is(err, auth.ErrAttemptStillCounted) {
		t.Errorf("SignIn with no turn = %v, want auth.ErrBusy and auth.ErrAttemptStillCounted", err)
	}

	if n := f.failures(t, auth.AccountBucket(adaEmail)); n != 1 {
		t.Errorf("failures counted = %d, want the attempt still counted", n)
	}
}

// cancelWhileBlocked runs lock in a transaction of its own, starts an attempt with password, cancels it once it waits
// for that lock, releases the lock and returns what the attempt ended with.
func (f *signInFixture) cancelWhileBlocked(t *testing.T, lock, password string) error {
	t.Helper()

	holder, err := f.pool.Begin(context.Background())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = holder.Rollback(context.Background()) })

	if _, err = holder.Exec(context.Background(), lock); err != nil {
		t.Fatalf("%s: %v", lock, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	result := make(chan error, 1)

	go func() {
		_, attemptErr := f.attemptIn(ctx, adaEmail, password, "192.0.2.7")
		result <- attemptErr
	}()

	testutil.AwaitLockWaiters(t, f.pool, 1)
	cancel()
	// Gives an attempt that heeds the cancellation the time to give up before the lock goes.
	time.Sleep(100 * time.Millisecond)

	if err = holder.Rollback(context.Background()); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	return <-result
}

// Hanging up must not keep a wrong password off the record.
func TestSignInRecordsAWrongPasswordOfAClientThatHasGone(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	f.createUser(t, adaEmail, adaPassword, f.hasher)

	err := f.cancelWhileBlocked(t, "LOCK TABLE security_events IN EXCLUSIVE MODE", wrongPassword)
	if !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Errorf("SignIn = %v, want auth.ErrInvalidCredentials", err)
	}

	if n := f.failedEvents(t, "wrong_password"); n != 1 {
		t.Errorf("wrong_password events = %d, want 1", n)
	}

	if n := f.failures(t, auth.AccountBucket(adaEmail)); n != 1 {
		t.Errorf("account failures = %d, want 1", n)
	}
}

// Once the password is right, a client that goes away cannot stop the sign-in half way: the attempt would then be
// settled without knowing whether it was settled already.
func TestSignInCancelledWhileItStoresTheSessionCompletes(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	f.createUser(t, adaEmail, adaPassword, f.hasher)

	err := f.cancelWhileBlocked(t, "SELECT 1 FROM users FOR UPDATE", adaPassword)
	if err != nil {
		t.Errorf("SignIn = %v, want success", err)
	}

	if n := f.sessionCount(t); n != 1 {
		t.Errorf("sessions = %d, want 1", n)
	}

	if a, s := f.failures(t, auth.AccountBucket(adaEmail)), f.failures(t, "ip:192.0.2.7"); a != 0 || s != 0 {
		t.Errorf("failures counted = %d (account), %d (source); want none", a, s)
	}
}

// A sign-in that fails before it commits has changed nothing, so its attempt is taken back.
func TestSignInWhoseSessionCannotBeStoredIsNoFailure(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	ada := f.createUser(t, adaEmail, adaPassword, f.hasher)
	f.exec(t, "ALTER TABLE security_events ADD CONSTRAINT refused CHECK (kind <> 'sign_in_succeeded')")

	if _, err := f.attempt(adaEmail, adaPassword, "192.0.2.7"); err == nil {
		t.Fatal("SignIn = nil, want the error of recording it")
	}

	f.requireUnchecked(t, ada, adaEmail)
}

// An error of COMMIT does not say whether the transaction, and with it the settlement of the attempt, took effect.
// Taking the attempt back then could take a second one off the source, which is somebody else's failure.
func TestSignInDoesNotSettleAgainWhenTheCommitFails(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	f.createUser(t, adaEmail, adaPassword, f.hasher)
	// Deferred, so that it raises at COMMIT.
	f.exec(t, `CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RAISE EXCEPTION ''refused''; END'`)
	f.exec(t, `CREATE CONSTRAINT TRIGGER refuse AFTER INSERT ON sessions DEFERRABLE INITIALLY DEFERRED
		FOR EACH ROW EXECUTE FUNCTION refuse()`)

	result, err := f.attempt(adaEmail, adaPassword, "192.0.2.7")
	if err == nil || result != (auth.SignInResult{}) {
		t.Fatalf("SignIn = %+v, %v; want only the error of the commit", result, err)
	}

	if a, s := f.failures(t, auth.AccountBucket(adaEmail)), f.failures(t, "ip:192.0.2.7"); a != 1 || s != 1 {
		t.Errorf("failures counted = %d (account), %d (source); want them left at 1 and 1", a, s)
	}
}

// changeWhileSigningIn starts n sign-ins of ada with her password and, once they all wait for her row, after having
// checked the password, runs change and commits it. It returns what the attempts ended with.
func (f *signInFixture) changeWhileSigningIn(
	t *testing.T,
	n int,
	ada uuid.UUID,
	change func(tx pgx.Tx) error,
) []error {
	t.Helper()

	ctx := context.Background()

	holder, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = holder.Rollback(ctx) })

	if _, err = holder.Exec(ctx, "SELECT 1 FROM users WHERE id = $1 FOR UPDATE", ada); err != nil {
		t.Fatalf("locking ada: %v", err)
	}

	errs := make([]error, n)

	var wg sync.WaitGroup

	for i := range n {
		wg.Go(func() { _, errs[i] = f.attempt(adaEmail, adaPassword, "192.0.2.7") })
	}

	testutil.AwaitLockWaiters(t, f.pool, n)

	if err = change(holder); err != nil {
		t.Fatalf("changing the account: %v", err)
	}

	if err = holder.Commit(ctx); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	wg.Wait()

	return errs
}

// requireRefusedMeanwhile fails unless the attempt ended as a failure for reason: no session, one event, counted.
func (f *signInFixture) requireRefusedMeanwhile(t *testing.T, err error, reason string) {
	t.Helper()

	if err != auth.ErrInvalidCredentials { //nolint:errorlint // the exact sentinel
		t.Errorf("SignIn = %v, want exactly auth.ErrInvalidCredentials", err)
	}

	if n := f.sessionCount(t); n != 0 {
		t.Errorf("sessions = %d, want none", n)
	}

	if n := f.failedEvents(t, reason); n != 1 || len(f.events(t)) != 1 {
		t.Errorf("security events = %+v, want one failure for %s", f.events(t), reason)
	}

	if a, s := f.failures(t, auth.AccountBucket(adaEmail)), f.failures(t, "ip:192.0.2.7"); a != 1 || s != 1 {
		t.Errorf("failures counted = %d (account), %d (source); want 1 and 1", a, s)
	}
}

func TestSignInIsRefusedWhenTheAccountIsDisabledMeanwhile(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	ada := f.createUser(t, adaEmail, adaPassword, f.hasher)

	errs := f.changeWhileSigningIn(t, 1, ada, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), "UPDATE users SET status = 'disabled' WHERE id = $1", ada)

		return err //nolint:wrapcheck // the test reports it
	})

	f.requireRefusedMeanwhile(t, errs[0], "account_disabled")
}

// A password that was replaced or removed while it was checked signs nobody in: a reset is the remedy against somebody
// who knows the password, and no session of theirs may follow it.
func TestSignInIsRefusedWhenThePasswordIsChangedMeanwhile(t *testing.T) {
	t.Parallel()

	older := fastParams()
	older.Iterations = 2

	for name, tt := range map[string]struct {
		// rehashing says that the old password is stored with older parameters, so the sign-in also rehashes it.
		rehashing, removed bool
		reason             string
	}{
		"replaced":                      {reason: "wrong_password"},
		"replaced while it is rehashed": {rehashing: true, reason: "wrong_password"},
		"removed":                       {removed: true, reason: "no_password"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newSignInFixture(t)
			hasher := f.hasher

			if tt.rehashing {
				hasher = auth.NewHasher(clock.NewFakeRandom(), older, passwordChecks)
			}

			ada := f.createUser(t, adaEmail, adaPassword, hasher)

			replacement, err := f.hasher.Hash(t.Context(), "the password after the reset")
			if err != nil {
				t.Fatalf("Hash: %v", err)
			}

			errs := f.changeWhileSigningIn(t, 1, ada, func(tx pgx.Tx) error {
				sql, args := "UPDATE password_credentials SET hash = $2 WHERE user_id = $1", []any{ada, replacement}
				if tt.removed {
					sql, args = "DELETE FROM password_credentials WHERE user_id = $1", []any{ada}
				}

				_, err := tx.Exec(context.Background(), sql, args...)

				return err //nolint:wrapcheck // the test reports it
			})

			f.requireRefusedMeanwhile(t, errs[0], tt.reason)

			if !tt.removed {
				if stored, _ := f.credential(t, ada); stored != replacement {
					t.Error("the sign-in overwrote the new password")
				}
			}
		})
	}
}

// Another sign-in may rehash the same password meanwhile. That changes the stored hash and not the password.
func TestSignInsThatOverlapBothSucceedWhenThePasswordIsRehashed(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	older := fastParams()
	older.Iterations = 2
	ada := f.createUser(t, adaEmail, adaPassword, auth.NewHasher(clock.NewFakeRandom(), older, passwordChecks))

	for i, err := range f.changeWhileSigningIn(t, 2, ada, func(pgx.Tx) error { return nil }) {
		if err != nil {
			t.Errorf("SignIn %d = %v, want success", i, err)
		}
	}

	if n := f.sessionCount(t); n != 2 {
		t.Errorf("sessions = %d, want 2", n)
	}

	hash, _ := f.credential(t, ada)
	if rehash, err := f.hasher.NeedsRehash(hash); rehash || err != nil {
		t.Errorf("NeedsRehash(stored hash) = %v, %v; want it rehashed", rehash, err)
	}

	if a, s := f.failures(t, auth.AccountBucket(adaEmail)), f.failures(t, "ip:192.0.2.7"); a != 0 || s != 0 {
		t.Errorf("failures counted = %d (account), %d (source); want none", a, s)
	}
}

// A stored hash that cannot be read is a fault of the service, not a guess of the user.
func TestSignInThatTheServiceCannotCheckIsNoFailure(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	ada := f.createUser(t, adaEmail, adaPassword, f.hasher)
	f.exec(t, "UPDATE password_credentials SET hash = 'not a hash'")

	if _, err := f.attempt(adaEmail, adaPassword, "192.0.2.7"); !errors.Is(err, auth.ErrMalformedHash) {
		t.Errorf("SignIn = %v, want auth.ErrMalformedHash", err)
	}

	f.requireUnchecked(t, ada, adaEmail)
}

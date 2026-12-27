package auth_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

const (
	idleTimeout     = 14 * 24 * time.Hour
	absoluteTimeout = 30 * 24 * time.Hour
	firefox         = "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0"
)

// signedInAt is the fake clock time at which the sessions in these tests are created.
func signedInAt() time.Time { return time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC) }

func clientAt(ip string) auth.ClientInfo {
	return auth.ClientInfo{UserAgent: firefox, IP: netip.MustParseAddr(ip)}
}

type sessionFixture struct {
	pool     *pgxpool.Pool
	queries  *dbq.Queries
	clock    *clock.FakeClock
	sessions *auth.Sessions
}

// newSessionFixture returns a session service with the default lifetimes (14 days idle, 30 days absolute) on a
// fresh database.
func newSessionFixture(t *testing.T) *sessionFixture {
	t.Helper()

	return newSessionFixtureWith(t, idleTimeout, absoluteTimeout)
}

func newSessionFixtureWith(t *testing.T, idle, absolute time.Duration) *sessionFixture {
	t.Helper()

	pool := testutil.MigratedPool(t)
	fakeClock := clock.NewFakeClock(signedInAt())

	return &sessionFixture{
		pool:    pool,
		queries: dbq.New(pool),
		clock:   fakeClock,
		sessions: auth.NewSessions(auth.SessionsConfig{
			DB:              store.NewDB(pool),
			Clock:           fakeClock,
			Random:          clock.NewFakeRandom(),
			IdleTimeout:     idle,
			AbsoluteTimeout: absolute,
		}),
	}
}

func (f *sessionFixture) createUser(t *testing.T, email string) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()

	_, err := f.pool.Exec(context.Background(),
		"INSERT INTO users (id, email, display_name, status, created_at) VALUES ($1, $2, 'Test User', 'active', $3)",
		id, email, signedInAt())
	if err != nil {
		t.Fatalf("creating the user %q: %v", email, err)
	}

	return id
}

// setStatus changes a user's status behind the service's back, as an administrator's action does.
func (f *sessionFixture) setStatus(t *testing.T, userID uuid.UUID, status string) {
	t.Helper()

	_, err := f.pool.Exec(context.Background(), "UPDATE users SET status = $2 WHERE id = $1", userID, status)
	if err != nil {
		t.Fatalf("setting the user's status: %v", err)
	}
}

func (f *sessionFixture) create(t *testing.T, userID uuid.UUID, client auth.ClientInfo) (auth.Session, string) {
	t.Helper()

	session, token, err := f.sessions.Create(context.Background(), userID, client)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	testutil.RegisterSecret(t, token)

	return session, token
}

// stored returns the database row of the session that token names.
func (f *sessionFixture) stored(t *testing.T, token string) dbq.Session {
	t.Helper()

	row, err := f.queries.GetSessionAndUserStatusByTokenHash(context.Background(), sha256Of(token))
	if err != nil {
		t.Fatalf("GetSessionAndUserStatusByTokenHash: %v", err)
	}

	return row.Session
}

func (f *sessionFixture) requireValid(t *testing.T, token string) auth.Session {
	t.Helper()

	session, err := f.sessions.Validate(context.Background(), token)
	if err != nil {
		t.Fatalf("Validate: %v, want a valid session", err)
	}

	return session
}

func (f *sessionFixture) requireInvalid(t *testing.T, token string) {
	t.Helper()

	session, err := f.sessions.Validate(context.Background(), token)
	if !errors.Is(err, auth.ErrNoSession) {
		t.Fatalf("Validate = %+v, %v; want auth.ErrNoSession", session, err)
	}
}

func sha256Of(token string) []byte {
	sum := sha256.Sum256([]byte(token))

	return sum[:]
}

func requireSameTime(t *testing.T, what string, got, want time.Time) {
	t.Helper()

	if !got.Equal(want) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

// The lifetimes of a session and what is kept of it: 001/FR-011.
func TestCreateStoresOnlyTheTokenHashAndTheSessionDetails(t *testing.T) {
	t.Parallel()

	f := newSessionFixture(t)
	userID := f.createUser(t, "ada@example.com")
	now := signedInAt()

	session, token := f.create(t, userID, clientAt("192.0.2.7"))

	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != clock.TokenBytes {
		t.Fatalf("token %q is not %d bytes of unpadded base64url (err %v)", token, clock.TokenBytes, err)
	}

	row := f.stored(t, token)
	if row.ID != session.ID || row.UserID != userID || session.UserID != userID {
		t.Errorf("stored id/user = %v/%v, session = %v/%v, want the session's for user %v",
			row.ID, row.UserID, session.ID, session.UserID, userID)
	}

	if strings.Contains(string(row.TokenHash), token) {
		t.Error("the stored token hash contains the token")
	}

	for _, got := range []auth.Session{session, f.requireValid(t, token)} {
		requireSameTime(t, "created_at", got.CreatedAt, now)
		requireSameTime(t, "authenticated_at", got.AuthenticatedAt, now)
		requireSameTime(t, "last_used_at", got.LastUsedAt, now)
		requireSameTime(t, "idle_expires_at", got.IdleExpiresAt, now.Add(idleTimeout))
		requireSameTime(t, "absolute_expires_at", got.AbsoluteExpiresAt, now.Add(absoluteTimeout))

		if got.UserAgent != firefox || got.IP != netip.MustParseAddr("192.0.2.7") {
			t.Errorf("user agent, ip = %q, %v; want %q, 192.0.2.7", got.UserAgent, got.IP, firefox)
		}
	}
}

func TestCreateGivesEachSessionItsOwnToken(t *testing.T) {
	t.Parallel()

	f := newSessionFixture(t)
	userID := f.createUser(t, "ada@example.com")

	first, firstToken := f.create(t, userID, clientAt("192.0.2.7"))
	second, secondToken := f.create(t, userID, clientAt("192.0.2.7"))

	if first.ID == second.ID || firstToken == secondToken {
		t.Fatalf("two sessions share an ID or token: %v/%v, %q/%q", first.ID, second.ID, firstToken, secondToken)
	}

	if got := f.requireValid(t, secondToken); got.ID != second.ID {
		t.Errorf("the second token names session %v, want %v", got.ID, second.ID)
	}
}

func TestCreateCleansTheDeviceDescription(t *testing.T) {
	t.Parallel()

	f := newSessionFixture(t)
	userID := f.createUser(t, "ada@example.com")

	tests := []struct {
		name, userAgent, want string
	}{
		{"truncated to 200 characters", strings.Repeat("é", 250), strings.Repeat("é", 200)},
		{"control characters removed", "Firefox\x00\x1b[31m on\tLinux", "Firefox[31m onLinux"},
		{"invalid UTF-8 removed", "Fire\xfffox", "Firefox"},
		{"surrounding space trimmed", "  Firefox  ", "Firefox"},
		{"empty when absent", "", ""},
	}

	for _, tt := range tests {
		session, token := f.create(t, userID, auth.ClientInfo{UserAgent: tt.userAgent})

		if session.UserAgent != tt.want {
			t.Errorf("%s: user agent = %q, want %q", tt.name, session.UserAgent, tt.want)
		}

		if row := f.stored(t, token); row.UserAgent != tt.want {
			t.Errorf("%s: stored user agent = %q, want %q", tt.name, row.UserAgent, tt.want)
		}
	}
}

func TestCreateRecordsTheClientAddress(t *testing.T) {
	t.Parallel()

	f := newSessionFixture(t)
	userID := f.createUser(t, "ada@example.com")

	tests := []struct {
		name string
		ip   netip.Addr
		want *netip.Addr
	}{
		{"IPv4", netip.MustParseAddr("192.0.2.7"), new(netip.MustParseAddr("192.0.2.7"))},
		{"IPv6", netip.MustParseAddr("2001:db8::9"), new(netip.MustParseAddr("2001:db8::9"))},
		{
			"IPv4-mapped IPv6 stored as IPv4", netip.MustParseAddr("::ffff:192.0.2.7"),
			new(netip.MustParseAddr("192.0.2.7")),
		},
		{"zone dropped", netip.MustParseAddr("fe80::1%eth0"), new(netip.MustParseAddr("fe80::1"))},
		{"unknown stored as NULL", netip.Addr{}, nil},
	}

	for _, tt := range tests {
		_, token := f.create(t, userID, auth.ClientInfo{UserAgent: firefox, IP: tt.ip})

		got := f.stored(t, token).Ip
		if (got == nil) != (tt.want == nil) || (got != nil && *got != *tt.want) {
			t.Errorf("%s: stored ip = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestCreateNeverLetsTheIdleExpiryPassTheAbsoluteExpiry(t *testing.T) {
	t.Parallel()

	f := newSessionFixtureWith(t, 2*time.Hour, time.Hour)
	userID := f.createUser(t, "ada@example.com")

	session, _ := f.create(t, userID, clientAt("192.0.2.7"))

	requireSameTime(t, "idle_expires_at", session.IdleExpiresAt, signedInAt().Add(time.Hour))
}

func TestValidateRejectsUnknownTokens(t *testing.T) {
	t.Parallel()

	f := newSessionFixture(t)
	userID := f.createUser(t, "ada@example.com")
	_, token := f.create(t, userID, clientAt("192.0.2.7"))

	f.requireInvalid(t, "")
	f.requireInvalid(t, token+"x")
	f.requireInvalid(t, base64.RawURLEncoding.EncodeToString(sha256Of(token)))
}

func TestValidateEndsAtTheIdleExpiry(t *testing.T) {
	t.Parallel()

	f := newSessionFixture(t)
	userID := f.createUser(t, "ada@example.com")
	_, token := f.create(t, userID, clientAt("192.0.2.7"))

	f.clock.Advance(idleTimeout - time.Second)
	f.requireValid(t, token)

	f.clock.Advance(time.Second)
	f.requireInvalid(t, token)
}

func TestValidateEndsAtTheAbsoluteExpiryHoweverRecentlyUsed(t *testing.T) {
	t.Parallel()

	f := newSessionFixture(t)
	userID := f.createUser(t, "ada@example.com")
	_, token := f.create(t, userID, clientAt("192.0.2.7"))
	ctx := context.Background()

	// Use the session every 10 days: the idle expiry keeps sliding, the absolute one does not.
	for range 2 {
		f.clock.Advance(10 * 24 * time.Hour)

		if _, err := f.sessions.Touch(ctx, f.requireValid(t, token), clientAt("192.0.2.7")); err != nil {
			t.Fatalf("Touch: %v", err)
		}
	}

	f.clock.Set(signedInAt().Add(absoluteTimeout - time.Second))
	f.requireValid(t, token)

	f.clock.Set(signedInAt().Add(absoluteTimeout))
	f.requireInvalid(t, token)
}

func TestValidateChecksTheAbsoluteExpiryOfAStoredSessionOnItsOwn(t *testing.T) {
	t.Parallel()

	f := newSessionFixture(t)
	userID := f.createUser(t, "ada@example.com")
	now := signedInAt()

	// A row whose idle expiry lies beyond its absolute expiry, which this service never writes: only the absolute
	// expiry can end it.
	const token = "stored-directly"
	_, err := f.queries.CreateSession(context.Background(), dbq.CreateSessionParams{
		ID: uuid.NewV7(), TokenHash: sha256Of(token), UserID: userID,
		CreatedAt: now, AuthenticatedAt: now, LastUsedAt: now,
		IdleExpiresAt: now.Add(2 * time.Hour), AbsoluteExpiresAt: now.Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	f.clock.Advance(time.Hour - time.Second)
	f.requireValid(t, token)

	f.clock.Advance(time.Second)
	f.requireInvalid(t, token)
}

func TestValidateRejectsTheSessionsOfADisabledUser(t *testing.T) {
	t.Parallel()

	f := newSessionFixture(t)
	userID := f.createUser(t, "ada@example.com")
	_, token := f.create(t, userID, clientAt("192.0.2.7"))
	f.setStatus(t, userID, "disabled")
	f.requireInvalid(t, token)
}

func TestTouchWritesAtMostOnceAMinute(t *testing.T) {
	t.Parallel()

	f := newSessionFixture(t)
	userID := f.createUser(t, "ada@example.com")
	session, token := f.create(t, userID, clientAt("192.0.2.7"))
	ctx := context.Background()

	f.clock.Advance(59 * time.Second)

	got, err := f.sessions.Touch(ctx, session, clientAt("198.51.100.4"))
	if err != nil {
		t.Fatalf("Touch: %v", err)
	}

	row := f.stored(t, token)
	requireSameTime(t, "last_used_at after 59s", row.LastUsedAt, signedInAt())
	requireSameTime(t, "idle_expires_at after 59s", row.IdleExpiresAt, signedInAt().Add(idleTimeout))

	if *row.Ip != netip.MustParseAddr("192.0.2.7") || got.IP != netip.MustParseAddr("192.0.2.7") {
		t.Errorf("ip after 59s = %v (returned %v), want 192.0.2.7 unchanged", *row.Ip, got.IP)
	}

	f.clock.Advance(time.Second)
	used := signedInAt().Add(time.Minute)

	got, err = f.sessions.Touch(ctx, got, clientAt("198.51.100.4"))
	if err != nil {
		t.Fatalf("Touch: %v", err)
	}

	row = f.stored(t, token)
	for what, pair := range map[string][2]time.Time{
		"stored last_used_at":     {row.LastUsedAt, used},
		"stored idle_expires_at":  {row.IdleExpiresAt, used.Add(idleTimeout)},
		"stored absolute_expires": {row.AbsoluteExpiresAt, signedInAt().Add(absoluteTimeout)},
		"last_used_at":            {got.LastUsedAt, used},
		"idle_expires_at":         {got.IdleExpiresAt, used.Add(idleTimeout)},
	} {
		requireSameTime(t, what, pair[0], pair[1])
	}

	if *row.Ip != netip.MustParseAddr("198.51.100.4") || got.IP != netip.MustParseAddr("198.51.100.4") {
		t.Errorf("ip after 60s = %v (returned %v), want 198.51.100.4", *row.Ip, got.IP)
	}
}

func TestTouchKeepsTheSessionAlivePastItsFirstIdleExpiry(t *testing.T) {
	t.Parallel()

	f := newSessionFixture(t)
	userID := f.createUser(t, "ada@example.com")
	_, token := f.create(t, userID, clientAt("192.0.2.7"))

	f.clock.Advance(idleTimeout - time.Hour)

	if _, err := f.sessions.Touch(context.Background(), f.requireValid(t, token), clientAt("192.0.2.7")); err != nil {
		t.Fatalf("Touch: %v", err)
	}

	f.clock.Advance(2 * time.Hour)
	f.requireValid(t, token)
}

func TestTouchNeverMovesTheIdleExpiryPastTheAbsoluteExpiry(t *testing.T) {
	t.Parallel()

	f := newSessionFixture(t)
	userID := f.createUser(t, "ada@example.com")
	got, token := f.create(t, userID, clientAt("192.0.2.7"))

	// Two uses, ten days apart: the idle expiry that follows the second would pass the absolute expiry.
	for range 2 {
		f.clock.Advance(10 * 24 * time.Hour)

		var err error
		if got, err = f.sessions.Touch(context.Background(), got, clientAt("192.0.2.7")); err != nil {
			t.Fatalf("Touch: %v", err)
		}
	}

	requireSameTime(t, "idle_expires_at", got.IdleExpiresAt, got.AbsoluteExpiresAt)
	requireSameTime(t, "stored idle_expires_at", f.stored(t, token).IdleExpiresAt, got.AbsoluteExpiresAt)
}

// A session that ended after it was validated, by a sign-out or a disable elsewhere, is not brought back by its use.
func TestTouchReportsASessionThatIsGone(t *testing.T) {
	t.Parallel()

	f := newSessionFixture(t)
	userID := f.createUser(t, "ada@example.com")
	session, _ := f.create(t, userID, clientAt("192.0.2.7"))
	ctx := context.Background()

	if err := f.sessions.Delete(ctx, userID, session.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	f.clock.Advance(time.Hour)

	if got, err := f.sessions.Touch(ctx, session, clientAt("192.0.2.7")); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("Touch of a deleted session = %+v, %v; want auth.ErrNoSession", got, err)
	}
}

func TestTouchDoesNotReviveAnExpiredSession(t *testing.T) {
	t.Parallel()

	f := newSessionFixture(t)
	userID := f.createUser(t, "ada@example.com")
	session, token := f.create(t, userID, clientAt("192.0.2.7"))

	f.clock.Advance(idleTimeout)

	got, err := f.sessions.Touch(context.Background(), session, clientAt("192.0.2.7"))
	if !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("Touch of an expired session = %+v, %v; want auth.ErrNoSession", got, err)
	}

	requireSameTime(t, "stored idle_expires_at", f.stored(t, token).IdleExpiresAt, signedInAt().Add(idleTimeout))
}

func TestTouchKeepsTheKnownAddressWhenTheClientsIsUnknown(t *testing.T) {
	t.Parallel()

	f := newSessionFixture(t)
	userID := f.createUser(t, "ada@example.com")
	session, token := f.create(t, userID, clientAt("192.0.2.7"))

	f.clock.Advance(time.Hour)

	got, err := f.sessions.Touch(context.Background(), session, auth.ClientInfo{UserAgent: firefox})
	if err != nil {
		t.Fatalf("Touch: %v", err)
	}

	if row := f.stored(t, token); row.Ip == nil || *row.Ip != netip.MustParseAddr("192.0.2.7") {
		t.Errorf("stored ip = %v, want 192.0.2.7 kept", row.Ip)
	}

	if got.IP != netip.MustParseAddr("192.0.2.7") {
		t.Errorf("returned ip = %v, want 192.0.2.7 kept", got.IP)
	}
}

// No user can end another's session: 001/SC-004.
func TestDeleteEndsOneSessionOfItsOwnerOnly(t *testing.T) {
	t.Parallel()

	f := newSessionFixture(t)
	ada := f.createUser(t, "ada@example.com")
	bob := f.createUser(t, "bob@example.com")
	session, token := f.create(t, ada, clientAt("192.0.2.7"))
	_, otherToken := f.create(t, ada, clientAt("192.0.2.7"))
	ctx := context.Background()

	if err := f.sessions.Delete(ctx, bob, session.ID); !errors.Is(err, auth.ErrNoSession) {
		t.Fatalf("Delete by another user = %v, want auth.ErrNoSession", err)
	}

	f.requireValid(t, token)

	if err := f.sessions.Delete(ctx, ada, session.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	f.requireInvalid(t, token)
	f.requireValid(t, otherToken)

	if _, err := f.queries.GetSessionAndUserStatusByTokenHash(ctx, sha256Of(token)); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("the deleted session's row: %v, want pgx.ErrNoRows", err)
	}

	if err := f.sessions.Delete(ctx, ada, session.ID); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("Delete again = %v, want auth.ErrNoSession", err)
	}
}

func TestCreateStoresNothingWithoutRandomness(t *testing.T) {
	t.Parallel()

	f := newSessionFixture(t)
	userID := f.createUser(t, "ada@example.com")
	sessions := auth.NewSessions(auth.SessionsConfig{
		DB: store.NewDB(f.pool), Clock: f.clock, Random: testutil.FailingRandom{},
		IdleTimeout: idleTimeout, AbsoluteTimeout: absoluteTimeout,
	})

	_, token, err := sessions.Create(context.Background(), userID, clientAt("192.0.2.7"))
	if !errors.Is(err, testutil.ErrNoEntropy) || token != "" {
		t.Fatalf("Create = %q, %v; want no token and testutil.ErrNoEntropy", token, err)
	}

	var stored int
	if err := f.pool.QueryRow(context.Background(), "SELECT count(*) FROM sessions").Scan(&stored); err != nil {
		t.Fatalf("counting the sessions: %v", err)
	}

	if stored != 0 {
		t.Errorf("%d sessions stored, want none", stored)
	}
}

// A database that fails says nothing about the session: the caller must not treat it as ended.
func TestADatabaseFailureIsNotAMissingSession(t *testing.T) {
	t.Parallel()

	f := newSessionFixture(t)
	userID := f.createUser(t, "ada@example.com")
	session, token := f.create(t, userID, clientAt("192.0.2.7"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	f.clock.Advance(time.Hour)

	_, validateErr := f.sessions.Validate(ctx, token)
	_, touchErr := f.sessions.Touch(ctx, session, clientAt("192.0.2.7"))
	_, _, createErr := f.sessions.Create(ctx, userID, clientAt("192.0.2.7"))

	for what, err := range map[string]error{
		"Validate": validateErr, "Touch": touchErr, "Create": createErr,
		"Delete": f.sessions.Delete(ctx, userID, session.ID),
	} {
		if !errors.Is(err, context.Canceled) || errors.Is(err, auth.ErrNoSession) {
			t.Errorf("%s = %v, want the database's failure", what, err)
		} else if strings.Contains(err.Error(), token) {
			t.Errorf("%s: the error contains the token", what)
		}
	}
}

func TestTouchLeavesAnotherUsersSessionUnchanged(t *testing.T) {
	t.Parallel()

	f := newSessionFixture(t)
	ada := f.createUser(t, "ada@example.com")
	bob := f.createUser(t, "bob@example.com")
	session, token := f.create(t, ada, clientAt("192.0.2.7"))
	before := f.stored(t, token)

	f.clock.Advance(time.Hour)

	session.UserID = bob

	_, err := f.sessions.Touch(context.Background(), session, clientAt("198.51.100.4"))
	if !errors.Is(err, auth.ErrNoSession) {
		t.Fatalf("Touch for another user = %v, want auth.ErrNoSession", err)
	}

	after := f.stored(t, token)
	requireSameTime(t, "last_used_at", after.LastUsedAt, before.LastUsedAt)
	requireSameTime(t, "idle_expires_at", after.IdleExpiresAt, before.IdleExpiresAt)

	if after.Ip == nil || *after.Ip != *before.Ip {
		t.Errorf("ip = %v, want %v kept", after.Ip, before.Ip)
	}
}

// A session made in a transaction of the caller exists only if that commits.
func TestCreateInStoresTheSessionWithTheTransaction(t *testing.T) {
	t.Parallel()

	f := newSessionFixture(t)
	userID := f.createUser(t, "ada@example.com")
	db := store.NewDB(f.pool)
	rollback := errors.New("rollback")

	var token string

	create := func(end error) error {
		return db.InTx(t.Context(), func(tx store.Tx) error {
			var err error

			_, token, err = f.sessions.CreateIn(t.Context(), tx, userID, clientAt("192.0.2.7"))
			if err != nil {
				return fmt.Errorf("CreateIn: %w", err)
			}

			testutil.RegisterSecret(t, token)

			return end
		})
	}

	if err := create(rollback); !errors.Is(err, rollback) {
		t.Fatalf("InTx = %v, want the rollback", err)
	}

	f.requireInvalid(t, token)

	if err := create(nil); err != nil {
		t.Fatalf("InTx = %v", err)
	}

	f.requireValid(t, token)
}

// signedOutEvent is what the tests compare of a signed_out security event.
type signedOutEvent struct {
	Kind          string
	Actor, Target uuid.UUID
	IP            netip.Addr
	OccurredAt    time.Time
}

func (f *sessionFixture) events(t *testing.T) []signedOutEvent {
	t.Helper()

	rows, err := f.pool.Query(context.Background(), `
		SELECT kind, actor_user_id, target_user_id, ip, occurred_at AT TIME ZONE 'UTC'
		FROM security_events ORDER BY occurred_at, id`)
	if err != nil {
		t.Fatalf("reading security events: %v", err)
	}

	events, err := pgx.CollectRows(rows, pgx.RowToStructByPos[signedOutEvent])
	if err != nil {
		t.Fatalf("reading security events: %v", err)
	}

	return events
}

func TestSignOutEndsTheSessionAndRecordsTheEvent(t *testing.T) {
	t.Parallel()

	f := newSessionFixture(t)
	ada := f.createUser(t, "ada@example.com")
	session, token := f.create(t, ada, clientAt("192.0.2.1"))
	f.clock.Advance(time.Hour)

	if err := f.sessions.SignOut(context.Background(), ada, session.ID, clientAt("2001:db8::9")); err != nil {
		t.Fatalf("SignOut: %v", err)
	}

	f.requireInvalid(t, token)

	want := signedOutEvent{
		Kind: "signed_out", Actor: ada, Target: ada, IP: netip.MustParseAddr("2001:db8::9"),
		OccurredAt: signedInAt().Add(time.Hour),
	}
	if events := f.events(t); len(events) != 1 || events[0] != want {
		t.Errorf("security events = %+v, want only %+v", events, want)
	}
}

func TestSignOutOfASessionThatIsNotTheUsersChangesNothing(t *testing.T) {
	t.Parallel()

	f := newSessionFixture(t)
	ada := f.createUser(t, "ada@example.com")
	bob := f.createUser(t, "bob@example.com")
	session, token := f.create(t, ada, clientAt("192.0.2.1"))
	ctx := context.Background()

	if err := f.sessions.SignOut(ctx, bob, session.ID, clientAt("192.0.2.2")); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("SignOut(another user's session) = %v, want ErrNoSession", err)
	}

	f.requireValid(t, token)

	if err := f.sessions.Delete(ctx, ada, session.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	if err := f.sessions.SignOut(ctx, ada, session.ID, clientAt("192.0.2.1")); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("SignOut(ended session) = %v, want ErrNoSession", err)
	}

	if events := f.events(t); len(events) != 0 {
		t.Errorf("security events = %+v, want none for a sign-out that ended nothing", events)
	}
}

// The session and the record of its end go together: a sign-out that cannot be recorded does not happen.
func TestSignOutThatCannotBeRecordedKeepsTheSession(t *testing.T) {
	t.Parallel()

	f := newSessionFixture(t)
	ada := f.createUser(t, "ada@example.com")
	session, token := f.create(t, ada, clientAt("192.0.2.1"))

	if _, err := f.pool.Exec(context.Background(), "ALTER TABLE security_events RENAME TO hidden_events"); err != nil {
		t.Fatalf("hiding the security events: %v", err)
	}

	if err := f.sessions.SignOut(context.Background(), ada, session.ID, clientAt("192.0.2.1")); err == nil {
		t.Fatal("SignOut succeeded without its record")
	}

	if _, err := f.sessions.Validate(context.Background(), token); err != nil {
		t.Errorf("Validate after a failed sign-out = %v, want the session", err)
	}
}

func TestASessionThatHasExpiredIsNotLocked(t *testing.T) {
	t.Parallel()

	f := newSessionFixture(t)
	user := f.createUser(t, "ada@example.com")

	session, token, err := f.sessions.Create(context.Background(), user, auth.ClientInfo{})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	testutil.RegisterSecret(t, token)

	lock := func(at time.Time) (live, recent error) {
		db := store.NewDB(f.pool)
		live = db.InTx(context.Background(), func(tx store.Tx) error {
			return auth.LockSession(context.Background(), tx, user, session.ID, at)
		})
		recent = db.InTx(context.Background(), func(tx store.Tx) error {
			return auth.LockRecentSession(context.Background(), tx, user, session.ID, at)
		})

		return live, recent //nolint:wrapcheck // compared with the sentinels
	}

	// Long after the sign-in the session is still there, though that sign-in is recent no more.
	live, recent := lock(session.IdleExpiresAt.Add(-time.Second))
	if live != nil || !errors.Is(recent, auth.ErrReconfirmationRequired) {
		t.Errorf("before the expiry: LockSession = %v, LockRecentSession = %v", live, recent)
	}

	live, recent = lock(session.IdleExpiresAt)
	if !errors.Is(live, auth.ErrNoSession) || !errors.Is(recent, auth.ErrNoSession) {
		t.Errorf("at the expiry: LockSession = %v, LockRecentSession = %v; want ErrNoSession", live, recent)
	}
}

package jobs_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/jobs"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// cleanupNow is the time of the fake clock, as a function so that no global state is shared between tests.
func cleanupNow() time.Time { return time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC) }

// boundary is a row that expires, or started, at a time around the point where it becomes removable.
type boundary struct {
	name string
	at   time.Time
	kept bool
}

// expiries are the expiry times around now: a row is gone from the moment it expires.
func expiries() []boundary {
	return []boundary{
		{"ended long ago", cleanupNow().Add(-1000 * time.Hour), false},
		{"ended a second ago", cleanupNow().Add(-time.Second), false},
		{"ending now", cleanupNow(), false},
		{"ending in a second", cleanupNow().Add(time.Second), true},
	}
}

// cleanupFixture is a migrated database, a user to own rows, and a worker whose clock reads cleanupNow().
type cleanupFixture struct {
	pool    *pgxpool.Pool
	capture *testutil.LogCapture
	worker  *jobs.CleanupWorker
	userID  uuid.UUID
	seq     byte
}

func newCleanupFixture(t *testing.T) *cleanupFixture {
	t.Helper()

	f := &cleanupFixture{
		pool:    testutil.MigratedPool(t),
		capture: testutil.NewLogCapture(t, observability.WithCorrelation),
		userID:  uuid.NewV7(),
	}
	f.worker = jobs.NewCleanupWorker(store.NewDB(f.pool), clock.NewFakeClock(cleanupNow()), f.capture.Logger())
	f.exec(t, `INSERT INTO users (id, email, display_name, status, created_at)
		VALUES ($1, 'ada@example.com', 'Ada', 'active', $2)`, f.userID, cleanupNow())

	return f
}

func (f *cleanupFixture) run(t *testing.T) {
	t.Helper()

	if err := f.worker.Work(context.Background(), &river.Job[jobs.CleanupArgs]{}); err != nil {
		t.Fatalf("Work: %v", err)
	}
}

// hash returns a distinct 32-byte token hash on every call.
func (f *cleanupFixture) hash() []byte {
	f.seq++

	h := make([]byte, 32)
	h[0] = f.seq

	return h
}

// session stores a session with the given expiry times and returns its ID.
func (f *cleanupFixture) session(t *testing.T, idle, absolute time.Time) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	f.exec(t, `INSERT INTO sessions (id, token_hash, user_id, created_at, authenticated_at, last_used_at,
		idle_expires_at, absolute_expires_at) VALUES ($1, $2, $3, $4, $4, $4, $5, $6)`,
		id, f.hash(), f.userID, cleanupNow().Add(-time.Hour), idle, absolute)

	return id
}

// link stores an invite link that expires at expiresAt, optionally used or revoked, and returns its ID. The email is
// unique per link, so links never collide on the open-link index.
func (f *cleanupFixture) link(t *testing.T, expiresAt time.Time, used, revoked bool) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	ended := cleanupNow().Add(-2 * time.Hour)

	var usedAt, revokedAt *time.Time

	if used {
		usedAt = &ended
	}

	if revoked {
		revokedAt = &ended
	}

	email, createdAt := id.String()+"@example.com", cleanupNow().Add(-48*time.Hour)
	f.exec(t, `INSERT INTO one_time_links (id, purpose, token_hash, email, issued_by, created_at, expires_at,
		used_at, revoked_at) VALUES ($1, 'invite', $2, $3, $4, $5, $6, $7, $8)`,
		id, f.hash(), email, f.userID, createdAt, expiresAt, usedAt, revokedAt)

	return id
}

// startedSignIn stores a sign-in that waits for a code until expiresAt and returns its ID.
func (f *cleanupFixture) startedSignIn(t *testing.T, expiresAt time.Time) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	f.exec(t, `INSERT INTO started_sign_ins (id, token_hash, user_id, expires_at) VALUES ($1, $2, $3, $4)`,
		id, f.hash(), f.userID, expiresAt)

	return id
}

// ceremony stores a passkey ceremony that expires at expiresAt and returns its ID.
func (f *cleanupFixture) ceremony(t *testing.T, expiresAt time.Time) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	f.exec(t, `INSERT INTO passkey_ceremonies (id, intent, data, expires_at) VALUES ($1, 'sign_in', '{}', $2)`,
		id, expiresAt)

	return id
}

// provider stores an identity provider and returns its ID.
func (f *cleanupFixture) provider(t *testing.T) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	f.exec(t, `INSERT INTO identity_providers (id, slug, display_name, issuer, client_id, enabled, created_at,
		updated_at) VALUES ($1, 'corp', 'Corp ID', 'https://id.example.com', 'tonesmith', true, $2, $2)`,
		id, cleanupNow())

	return id
}

// flow stores a sign-in flow at the provider that expires at expiresAt and returns its ID.
func (f *cleanupFixture) flow(t *testing.T, providerID uuid.UUID, expiresAt time.Time) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	f.exec(t, `INSERT INTO oidc_flows (id, provider_id, intent, nonce, pkce_verifier, expires_at)
		VALUES ($1, $2, 'signin', 'nonce', $3, $4)`, id, providerID, strings.Repeat("v", 43), expiresAt)

	return id
}

// throttle stores a throttle row.
func (f *cleanupFixture) throttle(t *testing.T, bucket string, windowStarted time.Time, blockedUntil *time.Time) {
	t.Helper()

	f.exec(t, `INSERT INTO auth_throttle (bucket, failures, window_started_at, blocked_until) VALUES ($1, 5, $2, $3)`,
		bucket, windowStarted, blockedUntil)
}

// event stores a security event that occurred at the given time and returns its ID.
func (f *cleanupFixture) event(t *testing.T, occurredAt time.Time) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	f.exec(t, `INSERT INTO security_events (id, occurred_at, kind) VALUES ($1, $2, 'signed_out')`, id, occurredAt)

	return id
}

// refusalMark stores the mark of a refusal recorded for subject in the period that ends at periodEnd.
func (f *cleanupFixture) refusalMark(t *testing.T, subject string, periodEnd time.Time) {
	t.Helper()

	f.exec(t, `INSERT INTO recorded_refusals (subject, period_ends_at) VALUES ($1, $2)`, subject, periodEnd)
}

func (f *cleanupFixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()

	if _, err := f.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// exists reports whether the table has a row with the given key in the given column.
func (f *cleanupFixture) exists(t *testing.T, table, column string, key any) bool {
	t.Helper()

	var found bool

	err := f.pool.QueryRow(context.Background(),
		`SELECT EXISTS (SELECT 1 FROM `+table+` WHERE `+column+` = $1)`, key).Scan(&found)
	if err != nil {
		t.Fatalf("looking up %s: %v", table, err)
	}

	return found
}

func (f *cleanupFixture) requireKept(t *testing.T, what, table, column string, key any, wantKept bool) {
	t.Helper()

	if got := f.exists(t, table, column, key); got != wantKept {
		t.Errorf("%s: kept = %v, want %v", what, got, wantKept)
	}
}

// 001/FR-053: what has expired is removed without anybody acting, and what is still in use stays.
func TestCleanupRemovesSessionsFromTheirIdleOrAbsoluteExpiry(t *testing.T) {
	t.Parallel()

	f := newCleanupFixture(t)
	later := cleanupNow().Add(time.Hour)

	for _, b := range expiries() {
		idle := f.session(t, b.at, later)
		absolute := f.session(t, later, b.at)

		f.run(t)

		f.requireKept(t, "a session with its idle expiry "+b.name, "sessions", "id", idle, b.kept)
		f.requireKept(t, "a session with its absolute expiry "+b.name, "sessions", "id", absolute, b.kept)
	}

	f.requireKept(t, "the user of the removed sessions", "users", "id", f.userID, true)
}

func TestCleanupRemovesLinksFromTheirExpiryWhateverTheirState(t *testing.T) {
	t.Parallel()

	f := newCleanupFixture(t)

	for _, b := range expiries() {
		open := f.link(t, b.at, false, false)
		used := f.link(t, b.at, true, false)
		revoked := f.link(t, b.at, false, true)

		f.run(t)

		f.requireKept(t, "an unused link "+b.name, "one_time_links", "id", open, b.kept)
		f.requireKept(t, "a used link "+b.name, "one_time_links", "id", used, b.kept)
		f.requireKept(t, "a revoked link "+b.name, "one_time_links", "id", revoked, b.kept)
	}
}

func TestCleanupRemovesStartedSignInsCeremoniesAndFlowsFromTheirExpiry(t *testing.T) {
	t.Parallel()

	f := newCleanupFixture(t)
	providerID := f.provider(t)

	for _, b := range expiries() {
		started := f.startedSignIn(t, b.at)
		ceremony := f.ceremony(t, b.at)
		flow := f.flow(t, providerID, b.at)

		f.run(t)

		f.requireKept(t, "a started sign-in "+b.name, "started_sign_ins", "id", started, b.kept)
		f.requireKept(t, "a passkey ceremony "+b.name, "passkey_ceremonies", "id", ceremony, b.kept)
		f.requireKept(t, "a sign-in flow "+b.name, "oidc_flows", "id", flow, b.kept)
	}

	f.requireKept(t, "the provider of the removed flows", "identity_providers", "id", providerID, true)
}

func TestCleanupRemovesTheRefusalMarksOfEndedPeriods(t *testing.T) {
	t.Parallel()

	f := newCleanupFixture(t)

	for _, b := range expiries() {
		f.refusalMark(t, "email:"+b.name, b.at)
	}

	f.run(t)

	for _, b := range expiries() {
		f.requireKept(t, "the mark of a period "+b.name, "recorded_refusals", "subject", "email:"+b.name, b.kept)
	}
}

// A throttle row counts for 15 minutes from the start of its window, and from the end of its block when that is
// later: the longer block of a further failure builds on it.
func TestCleanupKeepsThrottleRowsThatStillCount(t *testing.T) {
	t.Parallel()

	f := newCleanupFixture(t)
	cutoff := cleanupNow().Add(-auth.ThrottleWindow)
	longAgo := cleanupNow().Add(-24 * time.Hour)
	ahead := cleanupNow().Add(time.Minute)
	insideWindow, atCutoff, pastWindow := cutoff.Add(time.Second), cutoff, cutoff.Add(-time.Second)

	rows := []struct {
		bucket  string
		started time.Time
		blocked *time.Time
		kept    bool
	}{
		{"email:window-running@example.com", insideWindow, nil, true},
		{"email:window-over-now@example.com", atCutoff, nil, false},
		{"ip:203.0.113.1", pastWindow, nil, false},
		{"email:blocked@example.com", longAgo, &ahead, true},
		{"email:block-ended-recently@example.com", longAgo, &insideWindow, true},
		{"email:block-quiet-over-now@example.com", longAgo, &atCutoff, false},
		{"email:block-quiet-long-over@example.com", longAgo, &pastWindow, false},
		{"email:new-window-old-block@example.com", insideWindow, &longAgo, true},
	}

	for _, row := range rows {
		f.throttle(t, row.bucket, row.started, row.blocked)
	}

	f.run(t)

	for _, row := range rows {
		f.requireKept(t, "throttle bucket "+row.bucket, "auth_throttle", "bucket", row.bucket, row.kept)
	}
}

// A row that somebody else holds is left for the next run, so the cleanup never waits for one or deadlocks with it.
func TestCleanupDoesNotWaitForALockedRefusalMark(t *testing.T) {
	t.Parallel()

	f := newCleanupFixture(t)
	f.refusalMark(t, "email:ada@example.com", cleanupNow())
	f.refusalMark(t, "ip:203.0.113.9", cleanupNow())

	holder, err := f.pool.Begin(context.Background())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = holder.Rollback(context.Background()) })

	_, err = holder.Exec(context.Background(),
		"SELECT 1 FROM recorded_refusals WHERE subject = 'email:ada@example.com' FOR UPDATE")
	if err != nil {
		t.Fatalf("locking the mark: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), waitTimeout)
	defer cancel()

	if err = f.worker.Work(ctx, &river.Job[jobs.CleanupArgs]{}); err != nil {
		t.Fatalf("Work while a mark is locked: %v", err)
	}

	f.requireKept(t, "the locked mark", "recorded_refusals", "subject", "email:ada@example.com", true)
	f.requireKept(t, "the other ended mark", "recorded_refusals", "subject", "ip:203.0.113.9", false)
}

// 001/FR-044: events are kept for 180 days.
func TestCleanupRemovesSecurityEventsOlderThan180Days(t *testing.T) {
	t.Parallel()

	f := newCleanupFixture(t)
	cutoff := cleanupNow().Add(-180 * 24 * time.Hour)

	recent := f.event(t, cleanupNow())
	justInside := f.event(t, cutoff.Add(time.Second))
	atCutoff := f.event(t, cutoff)
	justOutside := f.event(t, cutoff.Add(-time.Second))
	old := f.event(t, cutoff.Add(-365*24*time.Hour))

	f.run(t)

	f.requireKept(t, "an event from now", "security_events", "id", recent, true)
	f.requireKept(t, "an event just inside 180 days", "security_events", "id", justInside, true)
	f.requireKept(t, "an event exactly 180 days old", "security_events", "id", atCutoff, true)
	f.requireKept(t, "an event just past 180 days", "security_events", "id", justOutside, false)
	f.requireKept(t, "an event a year older", "security_events", "id", old, false)
}

func TestCleanupLogsWhatItRemoved(t *testing.T) {
	t.Parallel()

	f := newCleanupFixture(t)
	f.session(t, cleanupNow(), cleanupNow())
	f.session(t, cleanupNow(), cleanupNow())
	f.link(t, cleanupNow(), false, false)
	providerID := f.provider(t)
	f.flow(t, providerID, cleanupNow())
	f.flow(t, providerID, cleanupNow().Add(-time.Minute))
	f.startedSignIn(t, cleanupNow())
	f.ceremony(t, cleanupNow())
	f.throttle(t, "ip:203.0.113.9", cleanupNow().Add(-time.Hour), nil)
	f.refusalMark(t, "ip:203.0.113.9", cleanupNow().Add(-time.Hour))
	f.event(t, cleanupNow().Add(-181*24*time.Hour))
	f.event(t, cleanupNow().Add(-182*24*time.Hour))
	f.event(t, cleanupNow().Add(-183*24*time.Hour))

	f.run(t)

	for _, entry := range f.capture.Entries() {
		if entry["msg"] != "expired data removed" {
			continue
		}

		want := map[string]float64{
			"sessions_deleted":           2,
			"links_deleted":              1,
			"oidc_flows_deleted":         2,
			"started_sign_ins_deleted":   1,
			"passkey_ceremonies_deleted": 1,
			"throttle_rows_deleted":      1,
			"refusal_marks_deleted":      1,
			"security_events_deleted":    3,
		}
		for key, count := range want {
			if entry[key] != count {
				t.Errorf("log %s = %v, want %v", key, entry[key], count)
			}
		}

		return
	}

	t.Fatalf("no log entry reports the removal:\n%s", f.capture.String())
}

func TestRegisteredCleanupRunsOnAStartedClient(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	capture := testutil.NewLogCapture(t, observability.WithCorrelation)
	registry := jobs.NewRegistry()

	if err := jobs.RegisterCleanup(registry, store.NewDB(pool), clock.RealClock{}, capture.Logger()); err != nil {
		t.Fatalf("RegisterCleanup: %v", err)
	}

	if kinds := registry.Kinds(); !slices.Equal(kinds, []string{"cleanup_expired"}) {
		t.Fatalf("kinds after RegisterCleanup = %v, want cleanup_expired alone", kinds)
	}

	// A throttle row and a security event that are long past their retention, in real time.
	long := time.Now().Add(-400 * 24 * time.Hour)
	f := &cleanupFixture{pool: pool}
	f.throttle(t, "ip:203.0.113.7", long, nil)
	id := f.event(t, long)

	client, err := jobs.New(jobs.Config{
		Pool: pool, Logger: capture.Logger(), Random: clock.NewFakeRandom(), Registry: registry,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if err = client.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), waitTimeout)
		defer cancel()

		_ = client.Stop(ctx)
	})

	// The periodic job runs once when the client starts, without waiting an hour.
	deadline := time.Now().Add(waitTimeout)
	for f.exists(t, "security_events", "id", id) || f.exists(t, "auth_throttle", "bucket", "ip:203.0.113.7") {
		if time.Now().After(deadline) {
			t.Fatalf("the periodic cleanup never ran\nlogs: %s", capture.String())
		}

		time.Sleep(50 * time.Millisecond)
	}

	// The schedule is the lasting retry: a run that keeps failing gives up before the next one is due, instead of
	// holding it back with a wait that grows with every attempt.
	var attempts int

	err = pool.QueryRow(context.Background(),
		`SELECT max_attempts FROM river_job WHERE kind = 'cleanup_expired'`).Scan(&attempts)
	if err != nil {
		t.Fatalf("reading the enqueued job: %v", err)
	}

	if attempts != 5 {
		t.Errorf("max attempts of the periodic cleanup = %d, want 5", attempts)
	}
}

func TestRegisterCleanupRejectsMissingDependencies(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	logger := testutil.NewLogCapture(t).Logger()

	for name, register := range map[string]func() error{
		"database": func() error { return jobs.RegisterCleanup(jobs.NewRegistry(), nil, clock.RealClock{}, logger) },
		"clock":    func() error { return jobs.RegisterCleanup(jobs.NewRegistry(), store.NewDB(pool), nil, logger) },
		"logger": func() error {
			return jobs.RegisterCleanup(jobs.NewRegistry(), store.NewDB(pool), clock.RealClock{}, nil)
		},
	} {
		if err := register(); err == nil {
			t.Errorf("RegisterCleanup without a %s succeeded, want an error", name)
		}
	}
}

// A run in which a delete failed is logged by the job runner as failed and is retried, so it must not also report a
// summary whose zero for the failed kind reads as "nothing to remove".
func TestAFailedCleanupReportsNoSummary(t *testing.T) {
	t.Parallel()

	f := newCleanupFixture(t)
	f.exec(t, `ALTER TABLE one_time_links RENAME TO hidden_links`)
	expired := f.session(t, cleanupNow().Add(-time.Hour), cleanupNow().Add(-time.Hour))

	err := f.worker.Work(context.Background(), &river.Job[jobs.CleanupArgs]{})
	if err == nil || !strings.Contains(err.Error(), "one-time links") {
		t.Fatalf("Work error = %v, want one naming the one-time links", err)
	}

	f.requireKept(t, "the expired session, removed although another delete failed", "sessions", "id", expired, false)

	if f.capture.Contains("expired data removed") {
		t.Errorf("a failed cleanup logged a summary:\n%s", f.capture.String())
	}
}

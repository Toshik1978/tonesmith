package auth_test

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove the throttling of failed sign-ins (001/FR-009) and how many guesses it leaves an
// attacker (001/SC-006).

const (
	accountBucket = "email:ada@example.com"
	otherAccount  = "email:grace@example.com"
	sourceBucket  = "ip:198.51.100.9"
)

// failedAt is the fake clock time of the first attempt in these tests.
func failedAt() time.Time { return time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC) }

type throttleFixture struct {
	pool     *pgxpool.Pool
	clock    *clock.FakeClock
	throttle *auth.Throttle
}

func newThrottleFixture(t *testing.T) *throttleFixture {
	t.Helper()

	pool := testutil.MigratedPool(t)
	fakeClock := clock.NewFakeClock(failedAt())

	return &throttleFixture{
		pool:     pool,
		clock:    fakeClock,
		throttle: auth.NewThrottle(store.NewDB(pool), fakeClock, nil),
	}
}

// failures returns the count stored for bucket, 0 when it has no row.
func (f *throttleFixture) failures(t *testing.T, bucket string) int {
	t.Helper()

	var n int

	err := f.pool.QueryRow(t.Context(),
		"SELECT coalesce(max(failures), 0) FROM auth_throttle WHERE bucket = $1", bucket).Scan(&n)
	if err != nil {
		t.Fatalf("reading the failures of %s: %v", bucket, err)
	}

	return n
}

// reserve reserves an attempt on buckets and fails the test unless it is granted.
func (f *throttleFixture) reserve(t *testing.T, buckets ...string) auth.Reservation {
	t.Helper()

	reservation, err := f.throttle.Reserve(t.Context(), buckets...)
	if err != nil {
		t.Fatalf("Reserve(%v) = %v, want granted", buckets, err)
	}

	return reservation
}

// fail makes n attempts on buckets that are never settled, so they stay counted as failures.
func (f *throttleFixture) fail(t *testing.T, n int, buckets ...string) {
	t.Helper()

	for range n {
		f.reserve(t, buckets...)
	}
}

// requireBlockedUntil checks that an attempt on buckets is refused now, with want as the time to retry at. A refused
// attempt counts nothing, so this changes no state.
func (f *throttleFixture) requireBlockedUntil(t *testing.T, want time.Time, buckets ...string) {
	t.Helper()

	_, err := f.throttle.Reserve(t.Context(), buckets...)

	var throttled *auth.ThrottledError
	if !errors.As(err, &throttled) {
		t.Fatalf("Reserve(%v) = %v, want an *auth.ThrottledError", buckets, err)
	}

	if !throttled.RetryAt.Equal(want) || throttled.RetryAt.Location() != time.UTC {
		t.Fatalf("Reserve(%v): retry at %v, want %v", buckets, throttled.RetryAt, want)
	}
}

// succeed settles an attempt that succeeded.
func (f *throttleFixture) succeed(t *testing.T, reservation auth.Reservation) {
	t.Helper()

	err := store.NewDB(f.pool).InTx(t.Context(), func(tx store.Tx) error {
		return f.throttle.RecordSuccessIn(t.Context(), tx, reservation)
	})
	if err != nil {
		t.Fatalf("RecordSuccessIn: %v", err)
	}
}

// takeBack settles an attempt whose password was never checked.
func (f *throttleFixture) takeBack(t *testing.T, reservation auth.Reservation) {
	t.Helper()

	if err := f.throttle.TakeBack(t.Context(), reservation); err != nil {
		t.Fatalf("TakeBack: %v", err)
	}
}

func TestThrottleBuckets(t *testing.T) {
	t.Parallel()

	accounts := map[string]string{
		"ada@example.com":          "email:ada@example.com",
		"  Ada@Example.COM\t":      "email:ada@example.com",
		"ADA.LOVELACE@EXAMPLE.COM": "email:ada.lovelace@example.com",
	}
	for email, want := range accounts {
		if got := auth.AccountBucket(email); got != want {
			t.Errorf("AccountBucket(%q) = %q, want %q", email, got, want)
		}
	}

	// An IPv6 subscriber holds a whole /64, so its addresses share a bucket.
	sources := map[string]string{
		"198.51.100.9":               "ip:198.51.100.9",
		"::ffff:198.51.100.9":        "ip:198.51.100.9",
		"2001:db8:1:2:3::7":          "ip:2001:db8:1:2::/64",
		"2001:db8:1:2:ffff:ffff:0:1": "ip:2001:db8:1:2::/64",
		"2001:db8:1:3::7":            "ip:2001:db8:1:3::/64",
		"fe80::1%eth0":               "ip:fe80::/64",
	}
	for ip, want := range sources {
		if got, ok := auth.SourceBucket(netip.MustParseAddr(ip)); !ok || got != want {
			t.Errorf("SourceBucket(%s) = %q, %v; want %q", ip, got, ok, want)
		}
	}

	if got, ok := auth.SourceBucket(netip.Addr{}); ok {
		t.Errorf("SourceBucket(unknown address) = %q, true; want no bucket", got)
	}
}

func TestThrottleBlocksAnAccountAfterFiveFailuresInTheWindow(t *testing.T) {
	t.Parallel()

	f := newThrottleFixture(t)

	f.fail(t, 4, accountBucket)
	f.clock.Advance(14*time.Minute + 59*time.Second)
	f.fail(t, 1, accountBucket) // the fifth, still in the window: checked, and it blocks for a minute

	want := f.clock.Now().Add(time.Minute)
	f.requireBlockedUntil(t, want, accountBucket)

	if n := f.failures(t, accountBucket); n != 5 {
		t.Errorf("failures after a refused attempt = %d, want 5", n)
	}

	f.clock.Set(want.Add(-time.Microsecond))
	f.requireBlockedUntil(t, want, accountBucket)

	f.clock.Set(want)
	f.reserve(t, accountBucket)
}

// An attacker who waits out every block, the only way to go on guessing at once, sees the blocks double up to 15
// minutes and stay there.
func TestThrottleDelayDoublesPerFailureUpToFifteenMinutes(t *testing.T) {
	t.Parallel()

	f := newThrottleFixture(t)

	f.fail(t, 4, accountBucket)

	delays := []time.Duration{
		time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute,
		15 * time.Minute, 15 * time.Minute, 15 * time.Minute, 15 * time.Minute,
	}
	for _, delay := range delays {
		f.fail(t, 1, accountBucket)
		until := f.clock.Now().Add(delay)
		f.requireBlockedUntil(t, until, accountBucket)
		f.clock.Set(until)
	}
}

func TestThrottleWindowExpiryStartsAfresh(t *testing.T) {
	t.Parallel()

	f := newThrottleFixture(t)

	f.fail(t, 4, accountBucket)
	f.clock.Advance(15 * time.Minute)
	f.fail(t, 4, accountBucket)

	if n := f.failures(t, accountBucket); n != 4 {
		t.Errorf("failures = %d, want 4 counted in the new window", n)
	}

	f.fail(t, 1, accountBucket)
	f.requireBlockedUntil(t, f.clock.Now().Add(time.Minute), accountBucket)
}

// The count starts again only after a full window has passed since the last block ended, however long ago the first
// failure was.
func TestThrottleQuietPeriodStartsAfresh(t *testing.T) {
	t.Parallel()

	f := newThrottleFixture(t)

	f.fail(t, 5, accountBucket) // blocked until a minute after failedAt

	f.clock.Set(failedAt().Add(16*time.Minute - time.Second))
	f.fail(t, 1, accountBucket)
	until := f.clock.Now().Add(2 * time.Minute)
	f.requireBlockedUntil(t, until, accountBucket)

	f.clock.Set(until.Add(15 * time.Minute))
	f.fail(t, 4, accountBucket)

	if n := f.failures(t, accountBucket); n != 4 {
		t.Errorf("failures = %d, want 4 counted afresh after the quiet period", n)
	}
}

// Somebody who starts guessing at one account gets more into the first hour by taking five guesses and waiting until
// they are forgotten than by waiting out each block, and neither way gets more than 20.
func TestThrottleLeavesAtMostTwentyGuessesInTheFirstHour(t *testing.T) {
	t.Parallel()

	for name, quiet := range map[string]time.Duration{
		"waits out each block":  0,
		"waits to be forgotten": 15 * time.Minute,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newThrottleFixture(t)
			guesses := 0

			for f.clock.Now().Before(failedAt().Add(time.Hour)) {
				_, err := f.throttle.Reserve(t.Context(), accountBucket)
				if err == nil {
					guesses++

					continue
				}

				var throttled *auth.ThrottledError
				if !errors.As(err, &throttled) {
					t.Fatalf("Reserve: %v", err)
				}

				f.clock.Set(throttled.RetryAt.Add(quiet))
			}

			if want := map[time.Duration]int{0: 11, 15 * time.Minute: 20}[quiet]; guesses != want {
				t.Errorf("%d guesses in the first hour, want %d", guesses, want)
			}
		})
	}
}

// A source is shared by everyone behind one address, so their typos must not lock the others out: it blocks only on
// its fiftieth failure, and then escalates as an account does.
func TestThrottleBlocksASourceAfterFiftyFailures(t *testing.T) {
	t.Parallel()

	f := newThrottleFixture(t)

	f.fail(t, 50, sourceBucket)
	f.requireBlockedUntil(t, failedAt().Add(time.Minute), sourceBucket)

	f.clock.Advance(time.Minute)
	f.fail(t, 1, sourceBucket)
	f.requireBlockedUntil(t, f.clock.Now().Add(2*time.Minute), sourceBucket)
}

func TestThrottleRefusesWhenAnyBucketIsBlockedAndCountsNothing(t *testing.T) {
	t.Parallel()

	f := newThrottleFixture(t)

	f.fail(t, 5, accountBucket)
	f.clock.Advance(30 * time.Second)
	f.fail(t, 5, otherAccount)

	// The later of the two blocks is the one to wait for.
	f.requireBlockedUntil(t, failedAt().Add(90*time.Second), accountBucket, otherAccount, sourceBucket)

	if n := f.failures(t, sourceBucket); n != 0 {
		t.Errorf("a refused attempt counted %d against a bucket that was not blocked", n)
	}

	f.reserve(t, sourceBucket)
}

func TestThrottleCountsARepeatedBucketOnce(t *testing.T) {
	t.Parallel()

	f := newThrottleFixture(t)

	f.reserve(t, accountBucket, accountBucket)

	if n := f.failures(t, accountBucket); n != 1 {
		t.Errorf("failures = %d, want 1", n)
	}
}

func TestThrottleWithoutBucketsDoesNothing(t *testing.T) {
	t.Parallel()

	f := newThrottleFixture(t)

	f.reserve(t)

	f.takeBack(t, auth.Reservation{})
	f.succeed(t, auth.Reservation{})
}

// Attempts made at the same moment are all held until as many as the pool allows are under way, so each would see the
// counts from before any other if checking and counting were not one step.
func TestThrottleReserveGrantsAtMostTheBlockingCountConcurrently(t *testing.T) {
	t.Parallel()

	f := newThrottleFixture(t)

	const workers = 24

	results := make(chan error, workers)

	var wg sync.WaitGroup

	holdUp(t, f.pool, "auth_throttle", int(f.pool.Config().MaxConns), func() {
		for i := range workers {
			// Half name the buckets in the other order, which must not deadlock.
			buckets := []string{accountBucket, sourceBucket}
			if i%2 == 1 {
				buckets = []string{sourceBucket, accountBucket}
			}

			wg.Go(func() {
				_, err := f.throttle.Reserve(t.Context(), buckets...)
				results <- err
			})
		}
	})

	wg.Wait()
	close(results)

	granted := 0

	for err := range results {
		var throttled *auth.ThrottledError

		switch {
		case err == nil:
			granted++
		case !errors.As(err, &throttled):
			t.Fatalf("Reserve: %v", err)
		}
	}

	if granted != 5 || f.failures(t, accountBucket) != 5 || f.failures(t, sourceBucket) != 5 {
		t.Errorf("granted %d of %d concurrent attempts, counted %d and %d; want 5 each", granted, workers,
			f.failures(t, accountBucket), f.failures(t, sourceBucket))
	}
}

// holdUp keeps every write to table waiting while start runs, until waiting connections wait for a lock.
func holdUp(t *testing.T, pool *pgxpool.Pool, table string, waiting int, start func()) {
	t.Helper()

	// The goroutines may take every connection of pool, so the lock is held and watched from another one.
	watching, err := pgxpool.NewWithConfig(t.Context(), pool.Config())
	if err != nil {
		t.Fatalf("opening a second pool: %v", err)
	}

	t.Cleanup(watching.Close)

	holder, err := watching.Begin(t.Context())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = holder.Rollback(context.Background()) })

	if _, err = holder.Exec(t.Context(), "LOCK TABLE "+table+" IN SHARE MODE"); err != nil {
		t.Fatalf("locking %s: %v", table, err)
	}

	start()
	testutil.AwaitLockWaiters(t, watching, waiting)

	if err = holder.Rollback(t.Context()); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
}

func TestThrottleSuccessClearsTheAccountAndTakesOneOffTheSource(t *testing.T) {
	t.Parallel()

	f := newThrottleFixture(t)

	// The fifth attempt blocks the account; its success clears the account and takes it off the source.
	f.fail(t, 4, accountBucket, sourceBucket)
	f.succeed(t, f.reserve(t, accountBucket, sourceBucket))

	if a, s := f.failures(t, accountBucket), f.failures(t, sourceBucket); a != 0 || s != 4 {
		t.Errorf("failures after the success = %d, %d; want 0 and 4", a, s)
	}

	f.reserve(t, accountBucket, sourceBucket)
}

// Once a bucket has been blocked, each further attempt that is checked sets a block as it is counted. One that turns
// out to be no failure takes that block with it.
func TestThrottleTakeBackAfterAnEndedBlockLeavesNoBlock(t *testing.T) {
	t.Parallel()

	f := newThrottleFixture(t)

	f.fail(t, 5, accountBucket)
	f.clock.Advance(time.Minute)
	f.takeBack(t, f.reserve(t, accountBucket))

	// The next failure is the sixth, as if the attempt had not been made.
	f.fail(t, 1, accountBucket)
	f.requireBlockedUntil(t, f.clock.Now().Add(2*time.Minute), accountBucket)
}

// A source may be a whole office: after a burst of failures, those who sign in successfully must not keep it blocked.
func TestThrottleSuccessesAloneNeverBlockASourceAgain(t *testing.T) {
	t.Parallel()

	f := newThrottleFixture(t)

	f.fail(t, 50, sourceBucket)
	f.clock.Advance(time.Minute)

	for range 30 {
		f.succeed(t, f.reserve(t, accountBucket, sourceBucket))
		f.succeed(t, f.reserve(t, otherAccount, sourceBucket))
		f.clock.Advance(2 * time.Minute)
	}
}

// Somebody with one valid account must not be able to wipe the source's escalation by signing in between guesses.
func TestThrottleSuccessDoesNotStartTheEscalationAfresh(t *testing.T) {
	t.Parallel()

	f := newThrottleFixture(t)

	f.fail(t, 50, sourceBucket) // blocked until a minute after failedAt

	// Signing in just within a window of the block, which alone keeps the failures counted.
	f.clock.Set(failedAt().Add(16*time.Minute - time.Second))
	f.succeed(t, f.reserve(t, accountBucket, sourceBucket))

	f.fail(t, 1, sourceBucket)
	f.requireBlockedUntil(t, f.clock.Now().Add(2*time.Minute), sourceBucket)
}

// An attempt may still be under way when the block it set has ended and another one fails.
func TestThrottleSettlingAnOlderAttemptKeepsTheBlockOfALaterFailure(t *testing.T) {
	t.Parallel()

	for name, settle := range map[string]func(*throttleFixture, *testing.T, auth.Reservation){
		"success":   (*throttleFixture).succeed,
		"take back": (*throttleFixture).takeBack,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newThrottleFixture(t)

			f.fail(t, 50, sourceBucket)
			f.clock.Advance(time.Minute)
			older := f.reserve(t, sourceBucket) // 51, blocked for 2 minutes
			f.clock.Advance(2 * time.Minute)
			f.fail(t, 1, sourceBucket) // 52, blocked for 4 minutes
			until := f.clock.Now().Add(4 * time.Minute)

			settle(f, t, older)

			f.requireBlockedUntil(t, until, sourceBucket)

			if n := f.failures(t, sourceBucket); n != 51 {
				t.Errorf("failures = %d, want 51", n)
			}
		})
	}
}

// reserveWhenOpen reserves an attempt on bucket, waiting out its block first if it has one.
func (f *throttleFixture) reserveWhenOpen(t *testing.T, bucket string) auth.Reservation {
	t.Helper()

	reservation, err := f.throttle.Reserve(t.Context(), bucket)

	if throttled, ok := errors.AsType[*auth.ThrottledError](err); ok {
		f.clock.Set(throttled.RetryAt)

		return f.reserve(t, bucket)
	}

	if err != nil {
		t.Fatalf("Reserve(%s): %v", bucket, err)
	}

	return reservation
}

// Two attempts under way together, around and above the count that starts blocking: neither order of settling may keep
// a block that the failures left do not warrant, or lift one that they do. The second is admitted once any block that
// the first set has ended, so a failure of the first blocks nothing any more.
func TestThrottleOverlappingAttemptsSettleInEitherOrder(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		before                  int
		firstFails, secondFails bool
		secondSettlesFirst      bool
		wantBlocked             bool
	}{
		"both succeed, reaching the count":           {before: 48},
		"both succeed, reaching the count, reversed": {before: 48, secondSettlesFirst: true},
		"both succeed, at the count":                 {before: 49},
		"both succeed, at the count, reversed":       {before: 49, secondSettlesFirst: true},
		"both succeed, above the count":              {before: 50},
		"both succeed, above the count, reversed":    {before: 50, secondSettlesFirst: true},
		"the first fails, below the count":           {before: 48, firstFails: true},
		"the second fails, below the count":          {before: 48, secondFails: true},
		"the first fails, at the count":              {before: 49, firstFails: true},
		"the second fails, at the count":             {before: 49, secondFails: true, wantBlocked: true},
		"both fail, reaching the count":              {before: 48, firstFails: true, secondFails: true, wantBlocked: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newThrottleFixture(t)
			f.fail(t, tc.before, sourceBucket)

			attempts := []auth.Reservation{f.reserveWhenOpen(t, sourceBucket), f.reserveWhenOpen(t, sourceBucket)}
			failed := []bool{tc.firstFails, tc.secondFails}

			if tc.secondSettlesFirst {
				slices.Reverse(attempts)
				slices.Reverse(failed)
			}

			want := tc.before

			for i, attempt := range attempts {
				if failed[i] {
					want++

					continue
				}

				f.takeBack(t, attempt)
			}

			if n := f.failures(t, sourceBucket); n != want {
				t.Errorf("failures = %d, want %d", n, want)
			}

			_, err := f.throttle.Reserve(t.Context(), sourceBucket)

			var throttled *auth.ThrottledError
			if blocked := errors.As(err, &throttled); blocked != tc.wantBlocked || (err != nil && !blocked) {
				t.Errorf("Reserve = %v, want blocked: %v", err, tc.wantBlocked)
			}
		})
	}
}

// The first failure of a new window is not the older attempt's to take back.
func TestThrottleSettlingAfterTheWindowEndedChangesNothing(t *testing.T) {
	t.Parallel()

	f := newThrottleFixture(t)

	f.fail(t, 1, sourceBucket)
	f.clock.Advance(15*time.Minute - time.Second)
	older := f.reserve(t, sourceBucket)
	f.clock.Advance(time.Second)
	f.fail(t, 1, sourceBucket)

	f.takeBack(t, older)

	if n := f.failures(t, sourceBucket); n != 1 {
		t.Errorf("failures = %d, want the 1 of the new window", n)
	}
}

func TestThrottleSettlingNeverTakesACountBelowZero(t *testing.T) {
	t.Parallel()

	f := newThrottleFixture(t)

	// The only attempt of a source is taken off to nothing, and settling it again finds nothing.
	only := f.reserve(t, sourceBucket)
	f.takeBack(t, only)
	f.takeBack(t, only)

	if n := f.failures(t, sourceBucket); n != 0 {
		t.Errorf("failures = %d, want 0", n)
	}
}

// Two people behind one address who sign in at the same moment both take their attempt off it.
func TestThrottleSuccessesAtOnceEachTakeOneOffTheSource(t *testing.T) {
	t.Parallel()

	f := newThrottleFixture(t)
	ada := f.reserve(t, accountBucket, sourceBucket)
	grace := f.reserve(t, otherAccount, sourceBucket)

	first, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = first.Rollback(context.Background()) })

	if err = f.throttle.RecordSuccessIn(t.Context(), first, ada); err != nil {
		t.Fatalf("RecordSuccessIn: %v", err)
	}

	second := make(chan error, 1)

	go func() {
		second <- store.NewDB(f.pool).InTx(t.Context(), func(tx store.Tx) error {
			return f.throttle.RecordSuccessIn(t.Context(), tx, grace)
		})
	}()

	testutil.AwaitLockWaiters(t, f.pool, 1)

	if err = first.Commit(t.Context()); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	if err = <-second; err != nil {
		t.Fatalf("the second RecordSuccessIn: %v", err)
	}

	if n := f.failures(t, sourceBucket); n != 0 {
		t.Errorf("%d attempts of the source still count after both succeeded, want none", n)
	}
}

// An attempt whose password was never checked is no failure of anybody.
func TestThrottleTakeBackUndoesAnAttemptOnEveryBucket(t *testing.T) {
	t.Parallel()

	f := newThrottleFixture(t)

	f.fail(t, 4, accountBucket, sourceBucket)
	f.takeBack(t, f.reserve(t, sourceBucket, accountBucket))

	if a, s := f.failures(t, accountBucket), f.failures(t, sourceBucket); a != 4 || s != 4 {
		t.Errorf("failures after taking back = %d, %d; want 4 and 4", a, s)
	}

	// The block that the attempt set is gone with it.
	f.reserve(t, accountBucket, sourceBucket)
}

// Clients are counted by their network: an IPv4 address as it is, an IPv6 address as its /64.
func TestSourceNetwork(t *testing.T) {
	t.Parallel()

	for address, want := range map[string]string{
		"192.0.2.7":                "192.0.2.7",
		"::ffff:192.0.2.7":         "192.0.2.7",
		"2001:db8:1:2:3:4:5:6":     "2001:db8:1:2::/64",
		"fe80::1%eth0":             "fe80::/64",
		"2001:db8:1:2:ffff::1%any": "2001:db8:1:2::/64",
	} {
		if got, ok := auth.SourceNetwork(netip.MustParseAddr(address)); !ok || got != want {
			t.Errorf("SourceNetwork(%s) = %q, %v, want %q", address, got, ok, want)
		}
	}

	if got, ok := auth.SourceNetwork(netip.Addr{}); ok {
		t.Errorf("SourceNetwork of no address = %q, want none", got)
	}
}

// startSource takes the lock of a start of class by address, empty for an unknown one, in tx and returns the source to
// store, empty for none.
func startSource(ctx context.Context, t *testing.T, tx store.Tx, class int32, address string) string {
	t.Helper()

	var ip netip.Addr
	if address != "" {
		ip = netip.MustParseAddr(address)
	}

	source, err := auth.LockSource(ctx, tx, class, ip)
	if err != nil {
		t.Errorf("LockSource(%d, %q): %v", class, address, err)
	}

	if source == nil {
		return ""
	}

	return *source
}

// Counting what a source has in progress and storing one more is one step only while its starts take turns.
func TestTheStartsOfOneSourceTakeTurns(t *testing.T) {
	t.Parallel()

	const class int32 = 1

	pool := testutil.MigratedPool(t)
	db := store.NewDB(pool)

	holder, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = holder.Rollback(context.Background()) })

	if got := startSource(t.Context(), t, holder, class, "2001:db8:0:1::1"); got != "2001:db8:0:1::/64" {
		t.Errorf("source = %q, want the /64 network", got)
	}

	// Others do not wait: another source, another kind of start, and a client whose address is unknown.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	err = db.InTx(ctx, func(tx store.Tx) error {
		if got := startSource(ctx, t, tx, class, "192.0.2.10"); got != "192.0.2.10" {
			t.Errorf("source = %q, want the address", got)
		}

		startSource(ctx, t, tx, class+1, "2001:db8:0:1::1")

		if got := startSource(ctx, t, tx, class, ""); got != "" {
			t.Errorf("source of an unknown address = %q, want none", got)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("starting beside the lock: %v", err)
	}

	started := make(chan error, 1)

	go func() {
		started <- db.InTx(context.Background(), func(tx store.Tx) error {
			startSource(context.Background(), t, tx, class, "2001:db8:0:1::2")

			return nil
		})
	}()

	testutil.AwaitLockWaiters(t, pool, 1)

	if err = holder.Rollback(t.Context()); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	if err = <-started; err != nil {
		t.Errorf("the start that waited: %v", err)
	}
}

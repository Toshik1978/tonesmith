package auth

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"net/netip"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

const (
	// ThrottleWindow is how long the failures of a bucket count from the first one, and how long after the last
	// block ends they keep counting.
	ThrottleWindow = 15 * time.Minute

	// throttleAccountBlockingFailures is the count of failures of an account within the window that starts blocking
	// it. The upsert needs a blocking count of at least 2 (queries/auth_throttle.sql).
	throttleAccountBlockingFailures = 5
	// throttleSourceBlockingFailures is the same for a source. A source is shared by everyone behind it (a
	// household, an office behind NAT, or every client when a reverse proxy is not listed in TRUSTED_PROXIES), so it
	// takes ten times as many: a few people's typos never lock the others out, while one source guessing across many
	// accounts is still stopped, and each account keeps its own five.
	throttleSourceBlockingFailures = 50
	// throttleFirstDelay is how long the first blocking failure blocks; each further one doubles it.
	throttleFirstDelay = time.Minute
	// throttleMaxDelay is the longest a single failure blocks.
	throttleMaxDelay = 15 * time.Minute

	accountBucketPrefix = "email:"
	sourceBucketPrefix  = "ip:"
	browserBucketPrefix = "browser:"
	// subscriberPrefixBits is the length of the IPv6 network that one subscriber holds.
	subscriberPrefixBits = 64
	// throttleLockClass is the first key of the advisory locks that serialise attempts on a bucket ("auth" in
	// ASCII); the second is a hash of the bucket. Two-key advisory locks do not overlap single-key ones.
	throttleLockClass int32 = 0x61757468
)

// ThrottledError is returned for an attempt refused, without checking the password, because the account it names or
// the source it comes from has failed too often.
type ThrottledError struct {
	// RetryAt is when the block ends and another attempt will be checked, in UTC.
	RetryAt time.Time
	// blocks are the buckets that refused the attempt, each with the end of its block.
	blocks map[string]time.Time
}

// Error describes the refusal.
func (e *ThrottledError) Error() string {
	return "auth: too many failed sign-ins; retry after " + e.RetryAt.Format(time.RFC3339)
}

// Throttle limits repeated sign-in failures per account and per source, a source being a client address, or the /64
// network of an IPv6 one. An attempt from a browser that [KnownBrowsers] knows for the account counts for that browser
// instead of the account, by the same rules, so that failures elsewhere do not refuse it. Failures are counted per
// bucket ([AccountBucket], [SourceBucket]) in the database, so every
// instance sees the same counts and a restart keeps them: within a 15-minute window, the fifth failure of an account
// or the fiftieth of a source blocks the bucket for a minute, and each further one doubles the block, up to 15
// minutes. The count starts afresh only after 15 quiet minutes since the last block ended, so waiting out each block
// leads to the longest block, not to new free attempts.
//
// An attempt is reserved ([Throttle.Reserve]) before the password is checked: a blocked bucket refuses it, otherwise
// it counts as a failure at once, so attempts made at the same moment cannot all pass a check made before any of them
// failed. An attempt that did not fail is settled afterwards, by [Throttle.RecordSuccessIn], [Throttle.TakeBack] or
// [Throttle.TakeBackIn], which undo what its [Reservation] did. It is safe for concurrent use.
type Throttle struct {
	db       *store.DB
	clock    clock.Clock
	browsers *KnownBrowsers
}

// Reservation is what [Throttle.Reserve] counted for one attempt, so that settling the attempt undoes that and nothing
// else. The zero Reservation counted nothing.
type Reservation struct {
	counted []countedBucket
}

// countedBucket is one bucket's share of a reservation.
type countedBucket struct {
	bucket string
	// window is the start of the window the attempt was counted in.
	window time.Time
	// block is the block the bucket had once the attempt was counted, and previous the one it had before. They differ
	// when the attempt set a block.
	block, previous *time.Time
}

// NewThrottle returns a Throttle that keeps its counts in db, reads the time from clk and counts the browsers that
// browsers knows apart; with nil it knows none.
func NewThrottle(db *store.DB, clk clock.Clock, browsers *KnownBrowsers) *Throttle {
	return &Throttle{db: db, clock: clk, browsers: browsers}
}

// AccountBucket returns the bucket of the account that a sign-in names: the email address, trimmed and lower-cased, so
// every spelling of one address shares a count, whether or not it has an account. The address is stored as part of
// the bucket, so the caller bounds its length.
func AccountBucket(email string) string {
	return accountBucketPrefix + NormalizeEmail(email)
}

// NormalizeEmail returns the one spelling of an address: the one under which its account is stored, looked up and
// counted. An account must be stored with it, because the database does not lower-case every letter outside ASCII as
// this does, and a sign-in asks for this spelling.
func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// SourceBucket returns the bucket of the source a sign-in comes from: the network that [SourceNetwork] names for the
// client address as the HTTP layer resolved it. It reports false for the zero Addr: an unknown source has no bucket.
func SourceBucket(ip netip.Addr) (string, bool) {
	network, ok := SourceNetwork(ip)
	if !ok {
		return "", false
	}

	return sourceBucketPrefix + network, true
}

// SourceNetwork returns the network that a client address stands for when clients are counted: an IPv4 address, an
// IPv4-mapped IPv6 address included, as it is, and an IPv6 address as its /64 network, without zone. A subscriber gets
// a whole /64, so counting single IPv6 addresses would let one client pass for as many as it likes. It reports false
// for the zero Addr: an unknown address has no network.
func SourceNetwork(ip netip.Addr) (string, bool) {
	if !ip.IsValid() {
		return "", false
	}

	ip = ip.Unmap().WithZone("")
	if ip.Is4() {
		return ip.String(), true
	}

	return netip.PrefixFrom(ip, subscriberPrefixBits).Masked().String(), true
}

// MaxOpenPerSource is how many of what anybody can start without proving who they are, each a stored row until it is
// finished or expires, one source ([SourceNetwork]) can have in progress at once.
const MaxOpenPerSource = 100

// LockSource makes the starts of one kind by the source of ip take turns until tx ends, and returns that source, to be
// stored with what is started: the caller counts what the source has open and stores one more in tx, up to
// [MaxOpenPerSource]. class is the first key of the advisory lock and tells the kinds apart. An unknown address has no
// source: nothing is locked and nil is returned.
func LockSource(ctx context.Context, tx store.Tx, class int32, ip netip.Addr) (*string, error) {
	source, known := SourceNetwork(ip)
	if !known {
		return nil, nil //nolint:nilnil // no source is what an unknown address has
	}

	err := dbq.New(tx).LockSource(ctx, dbq.LockSourceParams{Class: class, Source: source})
	if err != nil {
		return nil, fmt.Errorf("locking the source: %w", err)
	}

	return &source, nil
}

// Reserve admits one sign-in attempt on buckets, or refuses it. While any of them is blocked it returns a
// [*ThrottledError] with the end of the last block and counts nothing. Otherwise it counts the attempt as a failure
// against every bucket, and returns the reservation that settles the attempt. Checking the blocks and counting are one
// step under per-bucket advisory locks, held only for this short transaction and never during the password check, so
// however many attempts run at once, no more reach the check than the blocking count of each bucket allows.
func (t *Throttle) Reserve(ctx context.Context, buckets ...string) (Reservation, error) {
	buckets = distinctSorted(buckets)
	if len(buckets) == 0 {
		return Reservation{}, nil
	}

	now := t.clock.Now()

	var reservation Reservation

	err := t.db.InTx(ctx, func(tx store.Tx) error {
		queries := dbq.New(tx)

		if err := lockBuckets(ctx, queries, buckets); err != nil {
			return err
		}

		rows, err := queries.GetAuthThrottles(ctx, buckets)
		if err != nil {
			return fmt.Errorf("reading the sign-in throttle: %w", err)
		}

		if refusal := blockedBy(rows, now); refusal != nil {
			return refusal
		}

		counted, err := recordFailures(ctx, queries, buckets, now)
		if err != nil {
			return err
		}

		reservation = reservationOf(rows, counted)

		return nil
	})

	if throttled, ok := errors.AsType[*ThrottledError](err); ok {
		return Reservation{}, throttled
	}

	if err != nil {
		return Reservation{}, fmt.Errorf("reserving a sign-in attempt: %w", err)
	}

	return reservation, nil
}

// RecordSuccessIn settles an attempt that succeeded, in tx, which should be the transaction that stores the sign-in:
// it forgets the failures and blocks of the account, or of the known browser that it came from, and takes the attempt
// back off the source, so that successes never
// count towards a block. Failures of the source counted since the attempt keep the blocks they set, which may be one
// step longer than they would be without it; such a block goes only when the count falls below the blocking count.
func (*Throttle) RecordSuccessIn(ctx context.Context, tx store.Tx, reservation Reservation) error {
	queries := dbq.New(tx)

	if err := lockBuckets(ctx, queries, reservation.buckets()); err != nil {
		return err
	}

	for _, counted := range reservation.counted {
		if strings.HasPrefix(counted.bucket, sourceBucketPrefix) {
			if err := uncount(ctx, queries, counted); err != nil {
				return err
			}

			continue
		}

		if err := queries.DeleteAuthThrottle(ctx, counted.bucket); err != nil {
			return fmt.Errorf("resetting the sign-in throttle: %w", err)
		}
	}

	return nil
}

// TakeBack settles an attempt that was not decided, such as one whose password was never checked: that is no failure,
// and whoever came at a busy time must not be blocked for it. It takes the attempt off each bucket, with the block that
// it set. An attempt that is never settled stays a failure, so ctx must not be one that is cancelled with the request,
// as a cancelled wait for a turn is itself a reason to take the attempt back.
func (t *Throttle) TakeBack(ctx context.Context, reservation Reservation) error {
	err := t.db.InTx(ctx, func(tx store.Tx) error {
		return t.TakeBackIn(ctx, tx, reservation)
	})
	if err != nil {
		return fmt.Errorf("taking back a sign-in attempt: %w", err)
	}

	return nil
}

// TakeBackIn takes the attempt off each bucket like [Throttle.TakeBack], in tx. It also settles a right password that
// still needs a code, in the transaction that starts the step of the code: it is no failure, and no success either, so
// the failures counted before it, wrong codes included, stay.
func (*Throttle) TakeBackIn(ctx context.Context, tx store.Tx, reservation Reservation) error {
	queries := dbq.New(tx)

	if err := lockBuckets(ctx, queries, reservation.buckets()); err != nil {
		return err
	}

	for _, counted := range reservation.counted {
		if err := uncount(ctx, queries, counted); err != nil {
			return err
		}
	}

	return nil
}

// attemptBuckets returns the buckets that an attempt of client on the password or code of the account userID, which
// email names, counts against. userID is [uuid.Nil] when email has no account.
func (t *Throttle) attemptBuckets(userID uuid.UUID, email string, client ClientInfo) []string {
	account, known := t.browsers.bucket(client.BrowserMark, userID)
	if !known {
		account = AccountBucket(email)
	}

	buckets := []string{account}
	if source, ok := SourceBucket(client.IP); ok {
		buckets = append(buckets, source)
	}

	return buckets
}

// buckets returns the buckets the reservation counted against.
func (r Reservation) buckets() []string {
	buckets := make([]string, 0, len(r.counted))
	for _, counted := range r.counted {
		buckets = append(buckets, counted.bucket)
	}

	return buckets
}

// reservationOf describes the attempt that turned the rows before into the rows counted.
func reservationOf(before, counted []dbq.AuthThrottle) Reservation {
	previous := make(map[string]*time.Time, len(before))
	for _, row := range before {
		previous[row.Bucket] = row.BlockedUntil
	}

	reservation := Reservation{counted: make([]countedBucket, 0, len(counted))}
	for _, row := range counted {
		reservation.counted = append(reservation.counted, countedBucket{
			bucket: row.Bucket, window: row.WindowStartedAt,
			block: row.BlockedUntil, previous: previous[row.Bucket],
		})
	}

	// The rows follow the order of the buckets, in which a settlement takes the row locks too.
	slices.SortFunc(reservation.counted, func(a, b countedBucket) int { return strings.Compare(a.bucket, b.bucket) })

	return reservation
}

// uncount takes a counted attempt off its bucket, whose advisory lock the caller holds.
func uncount(ctx context.Context, queries *dbq.Queries, counted countedBucket) error {
	err := queries.UncountAuthFailure(ctx, dbq.UncountAuthFailureParams{
		Bucket:           counted.bucket,
		WindowStartedAt:  counted.window,
		BlockingFailures: blockingFailures(counted.bucket),
		SetBlock:         counted.block,
		PreviousBlock:    counted.previous,
	})
	if err != nil {
		return fmt.Errorf("taking back the sign-in attempt: %w", err)
	}

	return nil
}

// lockBuckets takes the advisory locks of buckets in ascending key order, so that concurrent reservations and
// settlements never wait on each other in a cycle. Two buckets that share a key merely wait for each other.
func lockBuckets(ctx context.Context, queries *dbq.Queries, buckets []string) error {
	keys := make([]int32, 0, len(buckets))

	for _, bucket := range buckets {
		hash := fnv.New32a()
		_, _ = hash.Write([]byte(bucket))
		keys = append(keys, int32(hash.Sum32())) //nolint:gosec // The bits are reused as a key; overflow is fine.
	}

	slices.Sort(keys)

	for _, key := range slices.Compact(keys) {
		err := queries.LockAuthThrottleKey(ctx, dbq.LockAuthThrottleKeyParams{Class: throttleLockClass, Key: key})
		if err != nil {
			return fmt.Errorf("locking the sign-in throttle: %w", err)
		}
	}

	return nil
}

// blockingFailures returns the count of failures within the window that starts blocking bucket.
func blockingFailures(bucket string) int32 {
	if strings.HasPrefix(bucket, sourceBucketPrefix) {
		return throttleSourceBlockingFailures
	}

	return throttleAccountBlockingFailures
}

// recordFailures counts a failure at now against each of buckets, which must be distinct and sorted, and returns their
// new rows. Buckets with the
// same blocking count are counted in one statement; the statements follow the sorted order, so concurrent callers lock
// the rows in the same order. The caller runs it in one transaction.
func recordFailures(ctx context.Context, queries *dbq.Queries, buckets []string, now time.Time) (
	[]dbq.AuthThrottle, error,
) {
	rows := make([]dbq.AuthThrottle, 0, len(buckets))

	for start := 0; start < len(buckets); {
		blocking := blockingFailures(buckets[start])

		end := start + 1
		for end < len(buckets) && blockingFailures(buckets[end]) == blocking {
			end++
		}

		counted, err := queries.RecordAuthFailures(ctx, dbq.RecordAuthFailuresParams{
			Buckets:           buckets[start:end],
			Now:               now,
			WindowCutoff:      now.Add(-ThrottleWindow),
			BlockingFailures:  blocking,
			FirstDelaySeconds: throttleFirstDelay.Seconds(),
			MaxDelaySeconds:   throttleMaxDelay.Seconds(),
		})
		if err != nil {
			return nil, fmt.Errorf("counting the sign-in attempt: %w", err)
		}

		rows = append(rows, counted...)
		start = end
	}

	return rows, nil
}

// blockedBy returns the refusal of an attempt at now on the buckets whose rows are rows, or nil when none of them is
// blocked.
func blockedBy(rows []dbq.AuthThrottle, now time.Time) *ThrottledError {
	var latest time.Time

	blocks := make(map[string]time.Time, len(rows))

	for _, row := range rows {
		if row.BlockedUntil == nil || !row.BlockedUntil.After(now) {
			continue
		}

		blocks[row.Bucket] = *row.BlockedUntil

		if row.BlockedUntil.After(latest) {
			latest = *row.BlockedUntil
		}
	}

	if latest.IsZero() {
		return nil
	}

	return &ThrottledError{RetryAt: latest.UTC(), blocks: blocks}
}

// distinctSorted returns buckets sorted and without repeats, as the failure upsert needs them.
func distinctSorted(buckets []string) []string {
	sorted := slices.Clone(buckets)
	slices.Sort(sorted)

	return slices.Compact(sorted)
}

-- name: RecordAuthFailures :many
-- RecordAuthFailures counts one failed sign-in against each of the given buckets in a single statement and returns
-- each bucket's new row, which says what an attempt has to undo should it turn out to be no failure. The buckets
-- must be distinct (a statement may not update a row twice) and should be sorted, so concurrent calls lock the rows
-- in the same order. Each row is updated from the version it locked, so concurrent failures are all counted.
--
-- A bucket's window goes on while it started after window_cutoff (now minus the window length) or its last block
-- ended after window_cutoff, so only a full window without failures since the last block starts the count afresh:
-- an attacker who waits out each block keeps escalating to the longest block instead of earning new free attempts.
-- Otherwise this failure starts a new window and drops the old block. When the count within the window reaches
-- blocking_failures, the bucket is blocked from now for first_delay_seconds, doubled for every further failure, at
-- most max_delay_seconds (the exponent is capped so the doubling cannot overflow). A new row counts its first failure
-- and is never blocked, so blocking_failures must be at least 2.
--
-- The parameters sit in the policy CTE because sqlc cannot place them inside the row sub-select of the update.
WITH policy AS (
    SELECT
        sqlc.arg(now)::timestamptz AS now,
        sqlc.arg(window_cutoff)::timestamptz AS window_cutoff,
        sqlc.arg(blocking_failures)::integer AS blocking_failures,
        sqlc.arg(first_delay_seconds)::float8 AS first_delay_seconds,
        sqlc.arg(max_delay_seconds)::float8 AS max_delay_seconds
)
INSERT INTO auth_throttle AS t (bucket, failures, window_started_at, blocked_until)
SELECT bucket, 1, policy.now, NULL::timestamptz
FROM unnest(sqlc.arg(buckets)::text[]) AS bucket, policy
ON CONFLICT (bucket) DO UPDATE SET (failures, window_started_at, blocked_until) = (
    SELECT
        CASE WHEN w.goes_on THEN t.failures + 1 ELSE 1 END,
        CASE WHEN w.goes_on THEN t.window_started_at ELSE p.now END,
        CASE
            WHEN NOT w.goes_on THEN NULL
            WHEN t.failures + 1 >= p.blocking_failures THEN
                p.now + make_interval(secs => least(
                    p.max_delay_seconds,
                    p.first_delay_seconds * 2 ^ least(t.failures + 1 - p.blocking_failures, 30)
                ))
            ELSE t.blocked_until
        END
    FROM policy AS p,
        LATERAL (
            SELECT t.window_started_at > p.window_cutoff
                OR coalesce(t.blocked_until > p.window_cutoff, false) AS goes_on
        ) AS w
)
RETURNING bucket, failures, window_started_at, blocked_until;

-- name: LockAuthThrottleKey :exec
-- LockAuthThrottleKey takes the transaction-scoped advisory lock (class, key) that serialises the sign-in attempts on
-- the buckets whose key it is, so checking a block and counting an attempt happen as one step. The caller takes the
-- keys of several buckets in ascending order, so transactions never wait on each other in a cycle.
SELECT pg_advisory_xact_lock(sqlc.arg(class)::integer, sqlc.arg(key)::integer);

-- name: LockSource :exec
-- LockSource takes the transaction-scoped advisory lock (class, hash of source) that serialises the starts of one kind
-- by one source, so that counting what it has open and storing one more happen as one step.
SELECT pg_advisory_xact_lock(sqlc.arg(class)::integer, hashtext(sqlc.arg(source)::text));

-- name: GetAuthThrottles :many
-- GetAuthThrottles returns the rows of the given buckets that exist, locked against concurrent changes until the
-- transaction ends.
SELECT * FROM auth_throttle WHERE bucket = ANY (sqlc.arg(buckets)::text[]) ORDER BY bucket FOR UPDATE;

-- name: UncountAuthFailure :exec
-- UncountAuthFailure takes one attempt off a bucket's count, never below zero, and undoes the block that this attempt
-- set: a bucket left with no attempt goes. It does nothing when the window is no longer the one the attempt was
-- counted in, as the count then holds only others.
--
-- A count below blocking_failures blocks nothing. Otherwise the block is replaced by previous_block, the one before
-- the attempt, only while it is still set_block, the one the attempt left: a block that a later failure set stays.
-- The previous block had ended when the attempt was admitted. It is restored and not cleared, because an ended block
-- keeps the window going, and a success must not start a guesser's escalation afresh.
WITH forgotten AS (
    DELETE FROM auth_throttle AS gone
    WHERE gone.bucket = sqlc.arg(bucket) AND gone.window_started_at = sqlc.arg(window_started_at)
        AND gone.failures <= 1
)
UPDATE auth_throttle
SET
    failures = failures - 1,
    blocked_until = CASE
        WHEN failures - 1 < sqlc.arg(blocking_failures)::integer THEN NULL
        WHEN blocked_until = sqlc.narg(set_block)::timestamptz THEN sqlc.narg(previous_block)::timestamptz
        ELSE blocked_until
    END
WHERE auth_throttle.bucket = sqlc.arg(bucket) AND auth_throttle.window_started_at = sqlc.arg(window_started_at)
    AND auth_throttle.failures > 1;

-- name: DeleteAuthThrottle :exec
-- DeleteAuthThrottle forgets the failures and blocks of a bucket, as a successful sign-in does for the account.
DELETE FROM auth_throttle WHERE bucket = sqlc.arg(bucket);

-- name: DeleteQuietAuthThrottles :execrows
-- DeleteQuietAuthThrottles removes the buckets that no longer count: those whose window started, and whose last block
-- (if any) ended, at or before window_cutoff (now minus the window length). A row inside a block, or within a window
-- length after one, stays, as the next block is longer because of it.
DELETE FROM auth_throttle
WHERE window_started_at <= @window_cutoff::timestamptz
    AND (blocked_until IS NULL OR blocked_until <= @window_cutoff::timestamptz);

-- name: DeleteEndedRecordedRefusals :execrows
-- DeleteEndedRecordedRefusals removes the marks of the refusals whose period has ended at the given time. It skips
-- those that somebody else holds, instead of waiting for them or deadlocking over them.
DELETE FROM recorded_refusals WHERE subject IN (
    SELECT ended.subject FROM recorded_refusals AS ended
    WHERE ended.period_ends_at <= @now::timestamptz
    FOR UPDATE SKIP LOCKED
);

-- name: MarkRefusalsRecorded :execrows
-- MarkRefusalsRecorded marks the refusals of the given subjects as recorded until the given ends of their periods, one
-- for each subject in the same order, and returns how many of the periods are new: none means that the refusal is
-- recorded already. The subjects must be distinct. The caller writes the event in the same transaction: a concurrent
-- caller waits for the row and then finds it marked, or marks it itself if the first one rolled back. The rows are
-- taken in the order of the subjects, so callers never wait on each other in a cycle.
--
-- With only_later a period is new only when it ends later than the marked one, so that an instance whose clock is
-- behind does not record again what another recorded. Without it any other end is new: a successful sign-in clears a
-- block but not its mark, and the blocks that follow start short again, so one may end earlier than the marked one.
INSERT INTO recorded_refusals AS r (subject, period_ends_at)
SELECT marks.subject, marks.period_ends_at
FROM (
    SELECT unnest(sqlc.arg(subjects)::text[]) AS subject,
        unnest(sqlc.arg(period_ends)::timestamptz[]) AS period_ends_at
) AS marks
ORDER BY marks.subject
ON CONFLICT (subject) DO UPDATE SET period_ends_at = excluded.period_ends_at
WHERE r.period_ends_at < excluded.period_ends_at
    OR (NOT sqlc.arg(only_later)::boolean AND r.period_ends_at <> excluded.period_ends_at);

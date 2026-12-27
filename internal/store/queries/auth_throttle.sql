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

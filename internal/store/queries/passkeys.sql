-- name: DeleteExpiredPasskeyCeremonies :execrows
-- DeleteExpiredPasskeyCeremonies removes the ceremonies that are past their expiry at the given time. It skips those
-- that somebody else holds, instead of waiting for them or deadlocking over them.
DELETE FROM passkey_ceremonies WHERE id IN (
    SELECT expired.id FROM passkey_ceremonies AS expired
    WHERE expired.expires_at <= @now::timestamptz
    FOR UPDATE SKIP LOCKED
);

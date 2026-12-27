-- name: DeleteExpiredStartedSignIns :execrows
-- DeleteExpiredStartedSignIns removes the sign-ins in progress that are past their expiry at the given time.
DELETE FROM started_sign_ins WHERE expires_at <= @now::timestamptz;

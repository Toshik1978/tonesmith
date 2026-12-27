-- name: DeleteExpiredSessions :execrows
-- DeleteExpiredSessions removes the sessions that are past their idle or absolute expiry at the given time.
DELETE FROM sessions WHERE idle_expires_at <= @now::timestamptz OR absolute_expires_at <= @now::timestamptz;

-- name: DeleteExpiredOneTimeLinks :execrows
-- DeleteExpiredOneTimeLinks removes the links that are past their expiry at the given time, whether they were used,
-- revoked or never touched: no state of an expired link is worth keeping. Links before their expiry stay, used or
-- revoked ones included.
DELETE FROM one_time_links WHERE expires_at <= @now::timestamptz;

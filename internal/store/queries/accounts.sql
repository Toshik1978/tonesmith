-- name: DeleteExpiredSessions :execrows
-- DeleteExpiredSessions removes the sessions that are past their idle or absolute expiry at the given time.
DELETE FROM sessions WHERE idle_expires_at <= @now::timestamptz OR absolute_expires_at <= @now::timestamptz;

-- name: DeleteExpiredOneTimeLinks :execrows
-- DeleteExpiredOneTimeLinks removes the links that are past their expiry at the given time, whether they were used,
-- revoked or never touched: no state of an expired link is worth keeping. Links before their expiry stay, used or
-- revoked ones included.
DELETE FROM one_time_links WHERE expires_at <= @now::timestamptz;

-- name: CreateSession :one
INSERT INTO sessions (
    id, token_hash, user_id, created_at, authenticated_at, last_used_at, idle_expires_at, absolute_expires_at,
    user_agent, ip
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
RETURNING *;

-- name: GetSessionAndUserStatusByTokenHash :one
-- GetSessionAndUserStatusByTokenHash returns the session with its user's status, which validating a session needs
-- on every request, in one round trip. It returns expired sessions too: the caller judges both expiry times against
-- its clock.
SELECT sqlc.embed(sessions), users.status AS user_status
FROM sessions
JOIN users ON users.id = sessions.user_id
WHERE sessions.token_hash = $1;

-- name: TouchSession :execrows
-- TouchSession records a use of the session: last use, the idle expiry that follows it, and the client address.
-- The absolute expiry never moves. It changes only a session of the given user that has not passed its idle expiry, which
-- never lies beyond the absolute one, and returns how many rows changed: 0 when the session is gone.
UPDATE sessions
SET last_used_at = sqlc.arg(last_used_at), idle_expires_at = sqlc.arg(idle_expires_at), ip = sqlc.arg(ip)
WHERE id = $1 AND user_id = $2 AND idle_expires_at > sqlc.arg(last_used_at);

-- name: DeleteSession :execrows
-- DeleteSession ends one session of the given user, and only theirs; it returns how many rows were deleted.
DELETE FROM sessions WHERE id = $1 AND user_id = $2;

-- name: GetPasswordSignInByEmail :one
-- GetPasswordSignInByEmail returns what a password sign-in needs of the user an email names, ignoring case: the ID,
-- the status and the password hash, NULL when the user has no password. It is one round trip whether or not the
-- user has a password, so the time it takes reveals no more than the lookup itself.
SELECT users.id, users.status, password_credentials.hash
FROM users
LEFT JOIN password_credentials ON password_credentials.user_id = users.id
WHERE lower(users.email) = lower($1);

-- name: SetUserLastSignIn :execrows
-- SetUserLastSignIn records a sign-in of an active user and returns how many rows changed: 0 when the user is unknown
-- or not active. The update locks the user's row, so a sign-in and a concurrent disable are ordered: the sign-in
-- either sees the user disabled, or commits first and its session is ended by the disable.
UPDATE users SET last_sign_in_at = sqlc.arg(last_sign_in_at)::timestamptz WHERE id = $1 AND status = 'active';

-- name: RehashPasswordCredential :execrows
-- RehashPasswordCredential replaces a user's password hash with one of the same password under the current
-- parameters, but only while the stored hash is still the one that was verified, so it never undoes a password change
-- made meanwhile. It returns how many rows changed.
UPDATE password_credentials
SET hash = sqlc.arg(hash), updated_at = sqlc.arg(updated_at)
WHERE user_id = sqlc.arg(user_id) AND hash = sqlc.arg(verified_hash)::text;

-- name: LockPasswordHash :one
-- LockPasswordHash returns a user's password hash as it is now and locks it, so that it stays so until the
-- transaction ends. The caller has locked the user's row already.
SELECT hash FROM password_credentials WHERE user_id = $1 FOR UPDATE;

-- name: CreateUser :exec
-- CreateUser adds an active user. The caller gives the email in the spelling that sign-in looks up.
INSERT INTO users (id, email, display_name, status, created_at)
VALUES ($1, $2, $3, 'active', $4);

-- name: GetUserByID :one
SELECT * FROM users WHERE id = $1;

-- name: CountUsersByEmail :one
-- CountUsersByEmail tells whether an email has an account, ignoring case (the same rule as the unique index).
SELECT count(*) FROM users WHERE lower(email) = lower($1);

-- name: CreatePasswordCredential :exec
-- CreatePasswordCredential sets the password of a user who has none yet.
INSERT INTO password_credentials (user_id, hash, updated_at)
VALUES ($1, $2, $3);

-- name: LockOneTimeLinkTarget :exec
-- LockOneTimeLinkTarget takes a transaction-scoped lock on a name, so that issuing links for one target is
-- serialised: of two concurrent issues the later one revokes the earlier one's link instead of colliding with it
-- on the open-link unique index.
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg(target)::text, 0));

-- name: RevokeOpenOneTimeLinksForEmail :exec
-- RevokeOpenOneTimeLinksForEmail revokes the link of the purpose that is still unused for the address, ignoring
-- case. An expired link that was never used counts too: it would otherwise still occupy the unique index.
UPDATE one_time_links
SET revoked_at = sqlc.arg(revoked_at)::timestamptz
WHERE purpose = $1 AND lower(email) = lower(sqlc.arg(email)::text) AND used_at IS NULL AND revoked_at IS NULL;

-- name: CreateOneTimeLink :exec
-- CreateOneTimeLink stores a link for an email address by the hash of its token. The caller revokes the open link of
-- the same purpose and address first, in the same transaction.
INSERT INTO one_time_links (id, purpose, token_hash, email, created_at, expires_at)
VALUES ($1, $2, $3, sqlc.arg(email)::text, $4, $5);

-- name: GetOneTimeLinkByTokenHash :one
-- GetOneTimeLinkByTokenHash returns the link whatever its state; the caller judges it against its clock.
SELECT * FROM one_time_links WHERE token_hash = $1;

-- name: MarkOneTimeLinkUsed :execrows
-- MarkOneTimeLinkUsed completes a link: it changes a row only while the link is open (not used, not revoked, not
-- expired at the given time), and then for exactly one of the callers that try.
UPDATE one_time_links
SET used_at = sqlc.arg(used_at)::timestamptz
WHERE id = $1 AND used_at IS NULL AND revoked_at IS NULL AND expires_at > sqlc.arg(used_at)::timestamptz;

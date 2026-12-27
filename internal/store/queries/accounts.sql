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

-- name: AdvanceUserLastSignIn :execrows
-- AdvanceUserLastSignIn records a sign-in of an active user like SetUserLastSignIn, unless one of the same time or later
-- is recorded: every request of a sign-in outside the service names its time, and only the first of them is news.
UPDATE users SET last_sign_in_at = sqlc.arg(last_sign_in_at)::timestamptz
WHERE id = $1 AND status = 'active'
    AND (last_sign_in_at IS NULL OR last_sign_in_at < sqlc.arg(last_sign_in_at)::timestamptz);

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

-- name: DeletePasswordCredential :exec
-- DeletePasswordCredential removes a user's password. The caller has locked the user's row.
DELETE FROM password_credentials WHERE user_id = $1;

-- name: CanSignIn :one
-- CanSignIn returns whether a user has a way to sign in: a password while @passwords_count is true, which the caller
-- passes as whether password sign-in is on; a passkey; or an identity whose provider is enabled. It is the one
-- definition of a way to sign in.
SELECT (
    (@passwords_count::boolean
        AND EXISTS (SELECT 1 FROM password_credentials WHERE password_credentials.user_id = @user_id))
    OR EXISTS (SELECT 1 FROM passkeys WHERE passkeys.user_id = @user_id)
    OR EXISTS (
        SELECT 1 FROM external_identities
        JOIN identity_providers ON identity_providers.id = external_identities.provider_id
        WHERE external_identities.user_id = @user_id AND identity_providers.enabled
    )
)::boolean AS can_sign_in;

-- name: CreateUser :exec
-- CreateUser adds an active user. The caller gives the email in the spelling that sign-in looks up.
INSERT INTO users (id, email, display_name, status, created_at)
VALUES ($1, $2, $3, 'active', $4);

-- name: GetUserByID :one
SELECT * FROM users WHERE id = $1;

-- name: GetUserByEmail :one
-- GetUserByEmail returns the account of an email, disabled or not, ignoring case.
SELECT * FROM users WHERE lower(email) = lower($1);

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
-- CreateOneTimeLink stores a link by the hash of its token, for an email address (setup, invite) or for a user (reset),
-- never both. The caller revokes the open link of the same purpose and target first, in the same transaction.
-- issued_by is null when no user issued the link.
INSERT INTO one_time_links (id, purpose, token_hash, email, user_id, issued_by, created_at, expires_at)
VALUES ($1, $2, $3, sqlc.narg(email), sqlc.narg(user_id), sqlc.narg(issued_by), $4, $5);

-- name: RevokeUnusedResetLink :exec
-- RevokeUnusedResetLink revokes the reset link of a user that is still unused, to make room for a new one. An expired
-- link counts too: it would otherwise still occupy the unique index.
UPDATE one_time_links
SET revoked_at = sqlc.arg(revoked_at)::timestamptz
WHERE purpose = 'reset' AND user_id = sqlc.arg(user_id)::uuid AND used_at IS NULL AND revoked_at IS NULL;

-- name: RevokeUnusedLinksIssuedBy :exec
-- RevokeUnusedLinksIssuedBy revokes every link that a user issued and that is still unused.
UPDATE one_time_links
SET revoked_at = sqlc.arg(revoked_at)::timestamptz
WHERE issued_by = sqlc.arg(issued_by)::uuid AND used_at IS NULL AND revoked_at IS NULL;

-- name: RevokeUnusedLinksOf :exec
-- RevokeUnusedLinksOf revokes the unused reset link of a user and every unused link that they issued.
UPDATE one_time_links
SET revoked_at = sqlc.arg(revoked_at)::timestamptz
WHERE (user_id = sqlc.arg(user_id)::uuid OR issued_by = sqlc.arg(user_id)::uuid)
    AND used_at IS NULL AND revoked_at IS NULL;

-- name: RevokeOpenResetLink :one
-- RevokeOpenResetLink revokes the open reset link of a user (not used, not revoked, not expired at the given time) and
-- returns its ID; with none open it returns no row.
UPDATE one_time_links
SET revoked_at = sqlc.arg(revoked_at)::timestamptz
WHERE purpose = 'reset' AND user_id = sqlc.arg(user_id)::uuid AND used_at IS NULL AND revoked_at IS NULL
    AND expires_at > sqlc.arg(revoked_at)::timestamptz
RETURNING id;

-- name: RevokeOpenInvite :one
-- RevokeOpenInvite revokes an invite that is still open (not used, not revoked, not expired at the given time) and
-- returns the address it was for; any other link returns no row. Of several callers, and of a caller and a completion,
-- exactly one changes the row.
UPDATE one_time_links
SET revoked_at = sqlc.arg(revoked_at)::timestamptz
WHERE id = $1 AND purpose = 'invite' AND used_at IS NULL AND revoked_at IS NULL
    AND expires_at > sqlc.arg(revoked_at)::timestamptz
RETURNING email::text AS email;

-- name: ListOpenInvites :many
-- ListOpenInvites returns the invites that are open at the given time, oldest first.
SELECT id, email::text AS email, created_at, expires_at
FROM one_time_links
WHERE purpose = 'invite' AND used_at IS NULL AND revoked_at IS NULL AND expires_at > sqlc.arg(now)::timestamptz
ORDER BY created_at, id;

-- name: GetOneTimeLinkByTokenHash :one
-- GetOneTimeLinkByTokenHash returns the link whatever its state; the caller judges it against its clock.
SELECT * FROM one_time_links WHERE token_hash = $1;

-- name: MarkOneTimeLinkUsed :execrows
-- MarkOneTimeLinkUsed completes a link: it changes a row only while the link is open (not used, not revoked, not
-- expired at the given time), and then for exactly one of the callers that try.
UPDATE one_time_links
SET used_at = sqlc.arg(used_at)::timestamptz
WHERE id = $1 AND used_at IS NULL AND revoked_at IS NULL AND expires_at > sqlc.arg(used_at)::timestamptz;

-- name: LockUser :one
-- LockUser returns a user and locks their row until the transaction ends. Every change of an account takes this lock
-- first, before the user's sessions, links and credentials, so changes of one account run one after another. The lock
-- leaves the key free: rows that merely refer to the user, such as a link they issued, do not wait for it.
SELECT * FROM users WHERE id = $1 FOR NO KEY UPDATE;

-- name: UpsertPasswordCredential :exec
-- UpsertPasswordCredential sets a user's password hash, whether or not they had a password.
INSERT INTO password_credentials (user_id, hash, updated_at)
VALUES ($1, $2, $3)
ON CONFLICT (user_id) DO UPDATE SET hash = EXCLUDED.hash, updated_at = EXCLUDED.updated_at;

-- name: DeleteSessionsForUser :exec
-- DeleteSessionsForUser ends every session of a user and the sign-ins that wait for a code.
WITH started AS (DELETE FROM started_sign_ins WHERE started_sign_ins.user_id = $1)
DELETE FROM sessions WHERE sessions.user_id = $1;

-- name: ListUsers :many
-- ListUsers returns every user, disabled ones included, oldest first, each with whether they have a confirmed
-- authenticator and the end of their reset link that is open at the given time (not used, not revoked, not expired), if
-- any. A unique index keeps at most one unused reset link per user, and a user has one authenticator at most, so no
-- user is returned twice. password, passkey and provider say by which of the three the user can sign in, by the
-- definition of CanSignIn: a password counts while @passwords_count is true.
SELECT sqlc.embed(users), one_time_links.expires_at AS reset_link_expires_at,
    (authenticators.user_id IS NOT NULL)::boolean AS has_authenticator,
    (sqlc.arg(passwords_count)::boolean
        AND EXISTS (SELECT 1 FROM password_credentials WHERE password_credentials.user_id = users.id)
    )::boolean AS password,
    EXISTS (SELECT 1 FROM passkeys WHERE passkeys.user_id = users.id)::boolean AS passkey,
    EXISTS (
        SELECT 1 FROM external_identities
        JOIN identity_providers ON identity_providers.id = external_identities.provider_id
        WHERE external_identities.user_id = users.id AND identity_providers.enabled
    )::boolean AS provider
FROM users
LEFT JOIN authenticators ON authenticators.user_id = users.id AND authenticators.confirmed_at IS NOT NULL
LEFT JOIN one_time_links ON one_time_links.user_id = users.id AND one_time_links.purpose = 'reset'
    AND one_time_links.used_at IS NULL AND one_time_links.revoked_at IS NULL
    AND one_time_links.expires_at > sqlc.arg(now)::timestamptz
ORDER BY users.created_at, users.id;

-- name: LockUsersByEmails :many
-- LockUsersByEmails returns the users, disabled ones included, who have one of the addresses, and locks their rows until
-- the transaction ends, in ID order so that concurrent callers cannot deadlock. Called with the configured
-- administrator addresses before one of them is disabled or deleted, it makes such changes run one after another: of two
-- that race, the later one waits and then sees what the earlier one left.
SELECT id, status FROM users
WHERE email = ANY (@emails::text[])
ORDER BY id
FOR NO KEY UPDATE;

-- name: SetUserStatus :exec
-- SetUserStatus enables or disables a user. The caller has locked the user's row and ends what a disabled user may not
-- keep.
UPDATE users SET status = $2 WHERE id = $1;

-- name: DeleteUser :exec
-- DeleteUser deletes a user and, through the cascading references, everything they own and the links they issued.
-- Security events stay and name the user by ID.
DELETE FROM users WHERE id = $1;

-- name: DeleteOneTimeLinksForEmail :exec
-- DeleteOneTimeLinksForEmail removes every setup link and invite for the address, whatever its state.
DELETE FROM one_time_links WHERE lower(email) = lower(sqlc.arg(email)::text);

-- name: DeleteRecordedRefusal :exec
-- DeleteRecordedRefusal forgets that a refusal of the subject is on record.
DELETE FROM recorded_refusals WHERE subject = $1;

-- name: SetUserDisplayName :one
-- SetUserDisplayName stores the name a user chose for themselves and returns the user. The caller has locked the
-- user's row and records the change.
UPDATE users SET display_name = $2 WHERE id = $1 RETURNING *;

-- name: GetPasswordChangeAccount :one
-- GetPasswordChangeAccount returns what a check of a signed-in user's password needs: the email, whose sign-in throttle
-- a wrong password counts against, and the password hash, NULL when the user has no password.
SELECT users.email, password_credentials.hash
FROM users
LEFT JOIN password_credentials ON password_credentials.user_id = users.id
WHERE users.id = $1;

-- name: LockSessionAuthenticatedAt :one
-- LockSessionAuthenticatedAt returns when the user of a session last authenticated, and when the session expires, and
-- locks the session's row until the transaction ends, so that the session cannot end meanwhile. It returns no row for
-- a session that is not the given user's, and expired ones too: the caller judges both expiry times against its clock.
-- The caller has locked the user's row already.
SELECT authenticated_at, idle_expires_at, absolute_expires_at FROM sessions WHERE id = $1 AND user_id = $2 FOR NO KEY UPDATE;

-- name: DeleteOtherSessionsForUser :exec
-- DeleteOtherSessionsForUser ends every session of a user but the one given, and the sign-ins that wait for a code.
WITH started AS (DELETE FROM started_sign_ins WHERE started_sign_ins.user_id = sqlc.arg(user_id))
DELETE FROM sessions WHERE sessions.user_id = sqlc.arg(user_id) AND sessions.id <> sqlc.arg(kept_id);

-- name: ListValidSessionsForUser :many
-- ListValidSessionsForUser returns the sessions of a user that are before both expiry times at the given time, most
-- recently used first.
SELECT * FROM sessions
WHERE user_id = sqlc.arg(user_id) AND idle_expires_at > sqlc.arg(now)::timestamptz
    AND absolute_expires_at > sqlc.arg(now)::timestamptz
ORDER BY last_used_at DESC, id DESC;

-- name: GetInviteEmail :one
-- GetInviteEmail returns the address of an invite, whatever its state; no row for any other link.
SELECT email::text AS email FROM one_time_links WHERE id = $1 AND purpose = 'invite';

-- name: LockAllUsers :many
-- LockAllUsers locks the rows of all users until the transaction ends and returns them, in ID order, the order of every
-- change that locks several users, so that two of them cannot deadlock. A change that decides on the ways to sign in
-- of anyone thereby waits for the removals that are under way, and those that follow see what it stored.
SELECT id, status FROM users ORDER BY id FOR NO KEY UPDATE;

-- name: ListActiveUserIDs :many
-- ListActiveUserIDs returns the IDs of the users whose accounts are active.
SELECT id FROM users WHERE status = 'active' ORDER BY id;

-- name: LockPasswordSignInSwitch :exec
-- LockPasswordSignInSwitch holds, until the transaction ends, the lock that the change of the password sign-in setting
-- takes against the accounts that are created with a password meanwhile: those have no row yet that the change could
-- lock.
SELECT pg_advisory_xact_lock(hashtextextended('auth.password_sign_in', 0));

-- name: SharePasswordSignInSwitch :exec
-- SharePasswordSignInSwitch is taken by each transaction that creates an account with a password, many at once, so
-- that the setting it reads afterwards cannot change before the account is stored.
SELECT pg_advisory_xact_lock_shared(hashtextextended('auth.password_sign_in', 0));

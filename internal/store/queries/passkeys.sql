-- name: DeleteExpiredPasskeyCeremonies :execrows
-- DeleteExpiredPasskeyCeremonies removes the ceremonies that are past their expiry at the given time. It skips those
-- that somebody else holds, instead of waiting for them or deadlocking over them.
DELETE FROM passkey_ceremonies WHERE id IN (
    SELECT expired.id FROM passkey_ceremonies AS expired
    WHERE expired.expires_at <= @now::timestamptz
    FOR UPDATE SKIP LOCKED
);

-- name: LockPasskeySignInSource :exec
-- LockPasskeySignInSource takes the transaction-scoped advisory lock (class, hash of source) that serialises the starts
-- of the sign-ins of one source, so that counting its open ceremonies and storing one more happen as one step.
SELECT pg_advisory_xact_lock(sqlc.arg(class)::integer, hashtext(sqlc.arg(source)::text));

-- name: CreatePasskeySignIn :execrows
-- CreatePasskeySignIn stores the ceremony of a sign-in, unless max_open ceremonies of its source are open at the given
-- time: then it returns 0. One without a source is always stored. The caller has locked the source.
INSERT INTO passkey_ceremonies (id, intent, data, expires_at, source)
SELECT sqlc.arg(id)::uuid, 'sign_in', sqlc.arg(data)::jsonb, sqlc.arg(expires_at)::timestamptz, sqlc.narg(source)::text
WHERE sqlc.narg(source)::text IS NULL OR (
    SELECT count(*) FROM passkey_ceremonies AS open
    WHERE open.source = sqlc.narg(source)::text AND open.expires_at > sqlc.arg(now)::timestamptz
) < sqlc.arg(max_open)::bigint;

-- name: ConsumePasskeySignIn :one
-- ConsumePasskeySignIn deletes the ceremony of a sign-in and returns its data, for exactly one caller. It returns no row
-- for an unknown, used or expired ceremony and for one that adds a passkey, which stays open.
DELETE FROM passkey_ceremonies
WHERE id = @id AND intent = 'sign_in' AND expires_at > @now::timestamptz
RETURNING data;

-- name: GetPasskeyByCredentialID :one
-- GetPasskeyByCredentialID returns the passkey that a device names, when it is one of the given user's.
SELECT * FROM passkeys WHERE credential_id = $1 AND user_id = $2;

-- name: SetPasskeyUsed :exec
-- SetPasskeyUsed stores the record of the library, with the new counter, and the time of a sign-in with a passkey of the
-- given user. The caller has locked the user's row.
UPDATE passkeys SET credential = @credential, last_used_at = @last_used_at::timestamptz
WHERE id = @id AND user_id = @user_id;

-- name: ListPasskeys :many
-- ListPasskeys returns the passkeys of a user, the first added first.
SELECT * FROM passkeys WHERE user_id = $1 ORDER BY created_at, id;

-- name: CreatePasskey :one
-- CreatePasskey stores a passkey of a user. The unique constraint on credential_id refuses one that is stored already,
-- for whichever user. The caller has locked the user's row.
INSERT INTO passkeys (id, user_id, credential_id, credential, name, created_at)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: RenamePasskey :one
-- RenamePasskey renames a passkey of the given user, and only theirs; no row when they have no such passkey. The caller
-- has locked the user's row.
UPDATE passkeys SET name = $3 WHERE id = $1 AND user_id = $2 RETURNING *;

-- name: DeletePasskey :execrows
-- DeletePasskey removes a passkey of the given user, and only theirs; it returns how many rows were deleted. The caller
-- has locked the user's row and keeps their last way to sign in.
DELETE FROM passkeys WHERE id = $1 AND user_id = $2;

-- name: CreatePasskeyAddition :exec
-- CreatePasskeyAddition stores the ceremony that a session started to add a passkey, in place of an earlier one of the
-- session. The caller has locked the session.
WITH replaced AS (DELETE FROM passkey_ceremonies WHERE passkey_ceremonies.session_id = @session_id::uuid)
INSERT INTO passkey_ceremonies (id, intent, session_id, data, expires_at)
VALUES (@id, 'add', @session_id::uuid, @data, @expires_at);

-- name: ConsumePasskeyAddition :one
-- ConsumePasskeyAddition deletes the ceremony with which a session adds a passkey and returns its data, for exactly one
-- caller. It returns no row for an unknown, used or expired ceremony and for one that another session started, which
-- stays open.
DELETE FROM passkey_ceremonies
WHERE id = @id AND intent = 'add' AND session_id = @session_id::uuid AND expires_at > @now::timestamptz
RETURNING data;

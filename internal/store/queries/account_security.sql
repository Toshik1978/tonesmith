-- name: CreateStartedSignIn :exec
-- CreateStartedSignIn stores a sign-in that passed the password and waits for a code.
INSERT INTO started_sign_ins (id, token_hash, user_id, expires_at) VALUES ($1, $2, $3, $4);

-- name: GetStartedSignIn :one
-- GetStartedSignIn returns the sign-in in progress with the given token, with the email of its user, whose sign-in
-- throttle a wrong code counts against. It returns no row for one that has expired at the given time or whose user is
-- not active.
SELECT started_sign_ins.id, started_sign_ins.user_id, users.email
FROM started_sign_ins
JOIN users ON users.id = started_sign_ins.user_id
WHERE started_sign_ins.token_hash = $1 AND started_sign_ins.expires_at > sqlc.arg(now)::timestamptz
    AND users.status = 'active';

-- name: DeleteStartedSignIn :execrows
-- DeleteStartedSignIn ends a sign-in in progress that is not past its expiry at the given time and returns how many
-- rows it deleted, so of two requests that finish it one wins.
DELETE FROM started_sign_ins WHERE id = $1 AND expires_at > sqlc.arg(now)::timestamptz;

-- name: DeleteStartedSignInsForUser :exec
-- DeleteStartedSignInsForUser ends the sign-ins of a user that wait for a code, and leaves their sessions.
DELETE FROM started_sign_ins WHERE user_id = $1;

-- name: DeleteExpiredStartedSignIns :execrows
-- DeleteExpiredStartedSignIns removes the sign-ins in progress that are past their expiry at the given time.
DELETE FROM started_sign_ins WHERE expires_at <= @now::timestamptz;

-- name: StartAuthenticator :execrows
-- StartAuthenticator starts the setup of a user's authenticator, or starts a waiting one again, and returns how many
-- rows it stored: 0 while the user has a confirmed one, which stays as it is.
INSERT INTO authenticators (user_id, created_at)
VALUES ($1, $2)
ON CONFLICT (user_id) DO UPDATE SET created_at = EXCLUDED.created_at WHERE authenticators.confirmed_at IS NULL;

-- name: ConfirmAuthenticator :execrows
-- ConfirmAuthenticator confirms the waiting setup of a user and returns how many rows changed: 0 without one. The
-- caller checks the first code in the same transaction.
UPDATE authenticators SET confirmed_at = sqlc.arg(confirmed_at)::timestamptz
WHERE user_id = $1 AND confirmed_at IS NULL;

-- name: UseAuthenticatorStep :execrows
-- UseAuthenticatorStep records the time step of a correct code of a user's confirmed authenticator and returns how many
-- rows changed: 0 when a code of this or a later step was accepted before, so of two requests with one code one wins.
UPDATE authenticators SET last_step = sqlc.arg(step)::bigint
WHERE user_id = $1 AND confirmed_at IS NOT NULL AND (last_step IS NULL OR last_step < sqlc.arg(step)::bigint);

-- name: DeleteAuthenticator :one
-- DeleteAuthenticator removes the authenticator of a user, a waiting setup included, and returns whether it was
-- confirmed; no row when there was none.
DELETE FROM authenticators WHERE user_id = $1 RETURNING (confirmed_at IS NOT NULL)::boolean AS confirmed;

-- name: GetAuthenticatorConfirmedAt :one
-- GetAuthenticatorConfirmedAt returns when a user confirmed their authenticator; no row without a confirmed one.
SELECT confirmed_at::timestamptz AS confirmed_at FROM authenticators WHERE user_id = $1 AND confirmed_at IS NOT NULL;

-- name: DeleteRecoveryCodes :exec
-- DeleteRecoveryCodes removes all recovery codes of a user, used or not.
DELETE FROM recovery_codes WHERE user_id = $1;

-- name: CreateRecoveryCodes :exec
-- CreateRecoveryCodes stores the hashes of new recovery codes of a user.
INSERT INTO recovery_codes (user_id, code_hash)
SELECT $1, unnest(sqlc.arg(code_hashes)::bytea[]);

-- name: UseRecoveryCode :execrows
-- UseRecoveryCode marks a recovery code of a user as used and returns how many rows changed: 0 for an unknown or used
-- code, so of two requests with one code one wins.
UPDATE recovery_codes SET used_at = sqlc.arg(used_at)::timestamptz
WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL;

-- name: CountRecoveryCodesLeft :one
-- CountRecoveryCodesLeft returns how many recovery codes of a user are not used.
SELECT count(*) FROM recovery_codes WHERE user_id = $1 AND used_at IS NULL;

-- name: IsAuthenticatorConfirmed :one
-- IsAuthenticatorConfirmed returns whether a user has a confirmed authenticator.
SELECT EXISTS (SELECT 1 FROM authenticators WHERE user_id = $1 AND confirmed_at IS NOT NULL);

-- name: DeleteExpiredOidcFlows :execrows
-- DeleteExpiredOidcFlows removes the sign-in flows that are past their expiry at the given time. It skips those that
-- somebody else holds, instead of waiting for them or deadlocking over them.
DELETE FROM oidc_flows WHERE id IN (
    SELECT expired.id FROM oidc_flows AS expired
    WHERE expired.expires_at <= @now::timestamptz
    FOR UPDATE SKIP LOCKED
);

-- name: CreateIdentityProvider :one
-- CreateIdentityProvider adds a provider; created_at and updated_at both start at the given time. The client secret is
-- not stored here.
INSERT INTO identity_providers (id, slug, display_name, issuer, client_id, scopes, enabled, created_at, updated_at)
VALUES (@id, @slug, @display_name, @issuer, @client_id, @scopes, @enabled, @created_at, @created_at)
RETURNING *;

-- name: UpdateIdentityProvider :one
-- UpdateIdentityProvider replaces a provider's configuration but its issuer, which is set when the provider is added,
-- and returns it. The caller has locked the provider.
UPDATE identity_providers
SET slug = @slug, display_name = @display_name, client_id = @client_id, scopes = @scopes, enabled = @enabled,
    updated_at = @updated_at
WHERE id = @id
RETURNING *;

-- name: DeleteIdentityProvider :exec
-- DeleteIdentityProvider deletes a provider and, through the cascading references, the identities linked through it
-- and its sign-ins in progress. The caller has locked the provider.
DELETE FROM identity_providers WHERE id = $1;

-- name: LockIdentityProvider :one
-- LockIdentityProvider returns a provider and locks its row until the transaction ends, so that a change decides on the
-- state it changes; no row for an unknown provider.
SELECT * FROM identity_providers WHERE id = $1 FOR UPDATE;

-- name: LockEnabledIdentityProvidersAnd :many
-- LockEnabledIdentityProvidersAnd returns the enabled providers and the provider of the ID, and locks their rows until
-- the transaction ends, in ID order so that concurrent callers cannot deadlock. A change that stops a provider signing
-- people in thereby knows which others do, and keeps them doing so until it commits.
SELECT * FROM identity_providers WHERE enabled OR id = $1 ORDER BY id FOR UPDATE;

-- name: LockUsersLinkedThrough :many
-- LockUsersLinkedThrough locks, in ID order, the rows of the users with an identity linked through the provider, so
-- that their ways to sign in cannot change until the transaction ends. It returns their IDs and whether their accounts
-- are active.
SELECT users.id, (users.status = 'active')::boolean AS active FROM users
WHERE users.id IN (
    SELECT external_identities.user_id FROM external_identities WHERE external_identities.provider_id = $1
)
ORDER BY users.id
FOR NO KEY UPDATE OF users;

-- name: DeleteSessionsLinkedThrough :exec
-- DeleteSessionsLinkedThrough ends every session of the users with an identity linked through the provider, and their
-- sign-ins that wait for a code, except those of the given user.
WITH linked AS (
    SELECT external_identities.user_id FROM external_identities
    WHERE external_identities.provider_id = sqlc.arg(provider_id)
        AND external_identities.user_id <> sqlc.arg(kept_user_id)
), started AS (
    DELETE FROM started_sign_ins WHERE started_sign_ins.user_id IN (SELECT linked.user_id FROM linked)
)
DELETE FROM sessions WHERE sessions.user_id IN (SELECT linked.user_id FROM linked);

-- name: GetIdentityProviderBySlug :one
-- GetIdentityProviderBySlug finds a provider by the slug in its redirect URI, whether or not it is enabled.
SELECT * FROM identity_providers WHERE slug = $1;

-- name: ListIdentityProviders :many
-- ListIdentityProviders returns every provider, disabled ones included, oldest first.
SELECT * FROM identity_providers ORDER BY created_at, id;

-- name: ListEnabledIdentityProviders :many
-- ListEnabledIdentityProviders returns the slug and name of the enabled providers, by name.
SELECT slug, display_name FROM identity_providers WHERE enabled ORDER BY display_name, slug;

-- name: CreateOidcFlow :execrows
-- CreateOidcFlow stores a flow as it starts, unless max_open flows of its source are open at the given time: then it
-- returns 0. One without a source is always stored. The caller has locked the source.
INSERT INTO oidc_flows (id, provider_id, intent, session_id, link_id, nonce, pkce_verifier, expires_at, source)
SELECT sqlc.arg(id)::uuid, sqlc.arg(provider_id)::uuid, sqlc.arg(intent)::text, sqlc.narg(session_id)::uuid,
    sqlc.narg(link_id)::uuid, sqlc.arg(nonce)::text, sqlc.arg(pkce_verifier)::text,
    sqlc.arg(expires_at)::timestamptz, sqlc.narg(source)::text
WHERE sqlc.narg(source)::text IS NULL OR (
    SELECT count(*) FROM oidc_flows AS open
    WHERE open.source = sqlc.narg(source)::text AND open.expires_at > sqlc.arg(now)::timestamptz
) < sqlc.arg(max_open)::bigint;

-- name: ConsumeOidcFlow :one
-- ConsumeOidcFlow deletes and returns the flow a callback's state names, for exactly one caller. It returns no row for
-- an unknown, used or expired flow.
DELETE FROM oidc_flows WHERE id = @id AND expires_at > @now::timestamptz
RETURNING *;

-- name: EndOidcSignIn :execrows
-- EndOidcSignIn removes the sign-in in progress that a callback's state names, whichever provider it is at. It touches
-- no flow that links an identity or completes an invite, and no expired one.
DELETE FROM oidc_flows WHERE id = @id AND intent = 'signin' AND expires_at > @now::timestamptz;

-- name: LockIdentityProviderForSignIn :one
-- LockIdentityProviderForSignIn returns an enabled provider and keeps it as it is until the transaction ends; others
-- may sign in through it meanwhile. It returns no row for a provider that is disabled or gone. The caller locks the
-- user's row first, as a change of a provider does.
SELECT * FROM identity_providers WHERE id = $1 AND enabled FOR SHARE;

-- name: GetExternalIdentityByIssuerSubject :one
-- GetExternalIdentityByIssuerSubject finds the identity a provider proved, by issuer and subject exactly, never by
-- email.
SELECT * FROM external_identities WHERE issuer = $1 AND subject = $2;

-- name: CreateExternalIdentity :exec
-- CreateExternalIdentity links an identity to a user. The unique constraints refuse one that is linked already and a
-- second one of a provider. The caller has locked the user's row.
INSERT INTO external_identities (id, user_id, provider_id, issuer, subject, email_hint, linked_at)
VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: ListExternalIdentitiesForUser :many
-- ListExternalIdentitiesForUser returns the identities of a user, with the slug and name of their provider, in the
-- order they were linked.
SELECT sqlc.embed(external_identities), identity_providers.slug AS provider_slug,
    identity_providers.display_name AS provider_name
FROM external_identities
JOIN identity_providers ON identity_providers.id = external_identities.provider_id
WHERE external_identities.user_id = $1
ORDER BY external_identities.linked_at, external_identities.id;

-- name: SetExternalIdentityLastUsed :exec
-- SetExternalIdentityLastUsed records a sign-in with an identity of the given user. The caller has locked the user's
-- row.
UPDATE external_identities SET last_used_at = @last_used_at::timestamptz WHERE id = @id AND user_id = @user_id;

-- name: DeleteExternalIdentity :one
-- DeleteExternalIdentity unlinks an identity of the given user, and only theirs, and returns the slug of its provider;
-- no row when they have no such identity. The caller has locked the user's row and keeps their last way to sign in.
DELETE FROM external_identities WHERE external_identities.id = @id AND external_identities.user_id = @user_id
RETURNING (SELECT slug FROM identity_providers WHERE identity_providers.id = external_identities.provider_id)::text;

-- name: LockEnabledIdentityProviders :many
-- LockEnabledIdentityProviders returns the IDs of the enabled providers and keeps them enabled until the transaction
-- ends, in ID order; others may sign in through them meanwhile. A change of a provider that would stop it signing
-- people in waits, and then reads what the caller stored.
SELECT id FROM identity_providers WHERE enabled ORDER BY id FOR SHARE;

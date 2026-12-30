# Data Model: Accounts

Migration `00003_accounts.sql`, after `00002_river.sql` (the vendored tables `river_*` of the job queue). IDs are UUIDs,
times `timestamptz`. "Owner" says how a row belongs to a user; deleting the user deletes what they own.

Conventions: tokens and codes are stored only as SHA-256 hashes of 32 bytes, which a check holds. A length or format that
the domain checks is not repeated in the schema. Administrator rights are not stored: they follow from `ADMIN_EMAILS` on
every request.

## users

| Field | Notes |
|---|---|
| `id` | primary key |
| `email` | unique without regard to case; stored trimmed and in lower case, the spelling that sign-in looks up; at most 254 characters |
| `display_name` | 1 to 80 characters |
| `status` | `active` or `disabled` |
| `created_at`, `last_sign_in_at` | the latter may be empty |

States: `active` ⇄ `disabled` by an administrator; either is deleted by an administrator, or by the user when active. The
last active administrator can be neither disabled nor deleted, also when two such changes race. Disabling ends the
sessions and revokes the open reset link, so enabling brings neither back. Deleting also removes what names the person
by their address: setup links and invites, the counted failures and recorded refusals of the address, and the address
in the security events. Failures counted for a client address stay.

## password_credentials

`user_id` (primary key, owner), `hash` (Argon2id with its parameters), `updated_at`. No row: the account has no password.

## one_time_links

`id`, `purpose` (`setup`, `invite`, `reset`), `token_hash` (unique), `email` (setup and invite), `user_id` (reset, owner),
`issued_by` (that user's deletion removes the link; empty for a link of the operator), `created_at`, `expires_at`, `used_at`, `revoked_at`.

- A check ties the purpose to its target. Two unique indexes allow one open link per purpose and email address or user.
- States: open → used, revoked or expired. A new link for the same target revokes the open one. All ended states look the
  same to whoever holds the link.
- A link ends with the access of its issuer: when they are disabled or deleted, sign out everywhere or
  are signed out by an administrator, get another password or remove it, or are no longer in `ADMIN_EMAILS`.
- A change or the removal of the password revokes the open reset link of the user.

## sessions

`id`, `token_hash` (unique), `user_id` (owner), `created_at`, `authenticated_at` (for "recent sign-in"), `last_used_at`
(written at most once a minute), `idle_expires_at`, `absolute_expires_at`, `user_agent` (cut at 200 characters), `ip`.

## started_sign_ins

A right password that waits for a code: `id`, `token_hash` (unique), `user_id` (owner), `expires_at` (10 minutes).

## authenticators, recovery_codes

- `authenticators`: `user_id` (primary key, owner), `created_at`, `confirmed_at` (empty: set-up not finished, has no
  effect), `last_step` (the last accepted step; only later ones are accepted). The key is the user's internal secret
  setting `auth.authenticator_key`.
- `recovery_codes`: `user_id` and `code_hash` (primary key, owner), `used_at`.

## passkeys, passkey_ceremonies

- `passkeys`: `id`, `user_id` (owner), `credential_id` (unique), `credential` (public key and counters as the library
  needs them), `name` (1 to 80 characters), `created_at`, `last_used_at`. At most 20 per user.
- `passkey_ceremonies`: `id`, `intent` (`add` with a `session_id`, `sign_in` without), `data`, `expires_at` (5 minutes),
  `source` (client address or network, for the limit). Taken once. A session has one `add` at a time: a new start replaces it.

## identity_providers, external_identities, oidc_flows

- `identity_providers`: `id`, `slug` (unique; lower-case letters, digits, hyphens; at most 40), `display_name` (at most
  60), `issuer` (never changed), `client_id`, `scopes` (with `openid`), `enabled`, `created_at`, `updated_at`. The client
  secret is the instance secret setting `oidc.<slug>.client_secret` and moves with the slug.
- `external_identities`: `id`, `user_id` (owner), `provider_id`, `issuer`, `subject`, `email_hint` (display only),
  `linked_at`, `last_used_at`. Unique by issuer and subject, and by user and provider. A `subject` has at most 255
  characters. An `email_hint` has at most 254; a longer one, or one with characters that are not shown, is not kept.
- `oidc_flows`: `id`, `provider_id`, `intent` (`signin`, `link` with a `session_id`, `invite` with a `link_id`), `nonce`,
  `pkce_verifier`, `expires_at` (10 minutes), `source` (at most 100 open ones each). Taken once.

## settings, key_checks

- `settings`: `scope` (`instance`, `user`), `user_id` (owner, only for `user`), `key`, either `value` or `ciphertext` with
  `key_id`, `updated_at`, `updated_by` (emptied when that user goes). Unique by scope, user and key. No row: the default.
- `key_checks`: `key_id` (primary key), `canary` (a known value encrypted under the key), `created_at`.

Declared by this feature:

| Key | Scope | Type | Default | Shown |
|---|---|---|---|---|
| `auth.password_sign_in` | instance | yes/no | yes | on the instance settings page |
| `oidc.<slug>.client_secret` | instance | secret | none | only as set or not, with its provider |
| `auth.authenticator_key` | user | secret, internal | none | nowhere |

## security_events

`id`, `occurred_at`, `kind`, `actor_user_id` and `target_user_id` (no foreign keys: they go on naming a deleted user), `target_email` (only for
people without an account: whom a setup link or an invite is for, or the address of a failed sign-in that no account has,
spelled as `users.email` is; a failed sign-in of an existing account names the user in `target_user_id` instead; emptied
when an account of that address is deleted), `ip`, `correlation_id`, `detail`
(JSON without personal data or secrets). Read newest first by `(occurred_at, id)`; removed after 180 days.

A failed sign-in with a passkey names nobody, whatever the cause: the user the device names is only a claim until the
signature holds. The event has the address of the client and the method; the cause is in the log.

Kinds: `sign_in_succeeded`, `sign_in_failed`, `signed_out`, `sessions_ended`, `invite_issued`, `invite_revoked`,
`invite_used`, `setup_link_issued`, `reset_link_issued`, `reset_link_revoked`, `password_changed`, `password_removed`,
`display_name_changed`, `user_disabled`, `user_enabled`, `user_deleted`, `account_deleted`, `identity_linked`,
`identity_unlinked`, `instance_setting_changed`, `provider_changed`, `data_exported`, `authenticator_added`,
`authenticator_removed`, `recovery_codes_created`, `recovery_code_used`, `passkey_added`, `passkey_removed`.
The library adds kinds of its own ([its contracts](../003-library/contracts/README.md#security-events)).

## auth_throttle, recorded_refusals

- `auth_throttle`: `bucket` (primary key; `email:…`, `ip:…` or `browser:<id of a session>`), `failures`, `window_started_at`, `blocked_until`.
- `recorded_refusals`: `subject` (primary key), `period_ends_at`: a refusal that anybody can repeat is recorded as an
  event once per subject and period. For a throttled sign-in the subject is the bucket and the period its block;
  otherwise the period is a quarter of an hour.

## Ways to sign in

A user can sign in when at least one of these holds: a password while password sign-in is on; a passkey; an identity at
an enabled provider. The rule has one home and guards removing a password, a passkey or an identity, disabling or
deleting a provider, and turning password sign-in off.

## Order of locks

Changes to an account lock, in this order: the administrators' rows when the last-administrator rule applies, the user,
then their sessions, links and credentials. Issuing a link locks the issuer and their session
first, then the target. A test runs deletion against each other change.

# Data export

The archive of a user's data holds what ToneSmith stores about that one user, in an open format that other programs can
read. It is a ZIP file of JSON documents, named `tonesmith-export-<YYYYMMDD>.zip` after the day of the export in UTC.
The format is `tonesmith-export`, version 1.

| File | Content |
|---|---|
| `manifest.json` | What the archive is and which files it holds. |
| `account.json` | The account. |
| `sessions.json` | The active sessions. |
| `identities.json` | The linked identities of identity providers. |
| `passkeys.json` | The passkeys. |
| `settings.json` | The user's settings. |
| `security-events.json` | The security events by or about the user. |

The files are read from one snapshot of the database, so they agree with each other. Times are in UTC, written as
RFC 3339.

A signed-in user downloads the archive of their own data in the web app, under **Settings**, **Account**, or with
`POST /api/v1/me/export` ([API](API.md)).

## Fields

- `manifest.json`: `format`, `version`, `exported_at` and `files`, the names of the other files of the archive.
- `account.json`: `id`, `email`, `display_name`, `status` (`active` or `disabled`), `created_at`, `last_sign_in_at`
  (`null` before the first sign-in), `has_password` and `has_authenticator`: whether an authenticator app is set up,
  `false` while a setup waits for its first code.
- `sessions.json`: a list, most recently used first, of the sessions that have not expired. Each entry has:
  - `id`, and `current`: whether it is the session the export was asked from.
  - `created_at`: when the user signed in. `authenticated_at`: when they last proved who they are in this session.
    `last_used_at`: when it was last used, recorded at most once a minute.
  - `idle_expires_at`: when it ends unless used before. `absolute_expires_at`: when it ends however much it is used.
  - `device`: what the browser called itself. `ip`: the address it was last recorded at, `null` when unknown.
- `identities.json`: a list of the identities that the user linked to their account
  ([Linked sign-in](AUTHENTICATION.md#linked-sign-in)), the first linked first. Each entry has `id`,
  `provider_slug` and `provider_name`, the provider's short and displayed name; `issuer` and `subject`, by which the
  provider knows the user; `email_hint`, the email address the provider reported when the identity was linked (`null`
  when none was kept); `linked_at`; and `last_used_at`, when it last signed in (`null` before the first time).
- `passkeys.json`: a list of the user's passkeys, the first added first. Each entry has `id`, `name`, `created_at` and
  `last_used_at`, when it last signed in (`null` before the first time).
- `settings.json`: a list of the user's settings. Settings that the service keeps for itself are not listed. There is
  no setting of a user's own to list yet, so the list is empty. Each entry has:
  - `key`: the name of the setting.
  - `type`: `string`, `boolean`, `integer`, `choice` or `secret`.
  - `secret`: whether the value is a secret. `set`: whether a value is stored.
  - `value`: the value in effect, the stored one or else the default: text for `string` and `choice`, `true` or `false`
    for `boolean`, a number for `integer`. It is `null` when there is none, and always for a secret.
  - `updated_at`: when the stored value was last changed, `null` when none is stored.
- `security-events.json`: a list, oldest first. Events that named the user by email address before they had an
  account, such as their invite, are among them. Each entry has:
  - `id` and `occurred_at`.
  - `kind`: what happened, one of the kinds below.
  - `actor` and `target`: who did it and whom it was done to. Each is `self` when the user is that party, `other` when
    someone else is, and `null` when there is none or that account has been deleted since. Nobody else is named.
  - `ip`: the address the action came from. It is given for what the user did, and for a failed sign-in on their account
    or with their address. Otherwise it is `null`: when somebody else acted, an administrator for example, the address
    is theirs. That includes an event whose actor has been deleted since.
  - `correlation_id`: the ID of the request that caused the event, which the log of the service carries too; empty when
    there was none.
  - `detail`: an object with further facts, empty when an event has none. It never holds the ID of an account. Its keys
    are:
    - `method`, of a sign-in: `password`, `passkey`, `oidc` (an identity provider, also when an invite was joined with
      one), `cloudflare_access` ([Cloudflare Access as the login](AUTHENTICATION.md#cloudflare-access-as-the-login)), or
      `setup_link`, `invite_link` or `reset_link` for a sign-in that followed the use of such a link. A sign-in that was
      finished with a code has `password`, also after a reset link.
    - `second`, of a sign-in that needed a second step: `code`, a code of an authenticator app, or `recovery_code`.
    - `reason`, of a failed sign-in: `unknown_email`, `no_password`, `wrong_password`, `account_disabled`, `throttled`,
      `wrong_current_password` (a wrong password given by a signed-in user), `wrong_code` (a wrong code of an
      authenticator app, or a wrong recovery code, after the right password) or `password_sign_in_off` (password sign-in
      was off, so nothing was checked; recorded once per client address and quarter of an hour). A failed sign-in at an
      identity provider has `account_disabled`, or `provider_gone` (the provider was disabled or removed while the
      sign-in was being finished).
    - `link_id`: the ID of the one-time link the event is about. It is not the link's token and opens nothing.
    - `provider`: the slug of the identity provider that a sign-in used, that an identity was linked to or unlinked
      from, or that was changed.
    - `identity_id`: the `id` of the identity that was linked or unlinked, as in `identities.json`.
    - `action`, of a change of a provider: `created`, `updated` or `deleted`. `previous_slug`: the slug it had before,
      when the change gave it another.
    - `key`: the name of the instance setting that was changed.

| `kind` | What happened |
|---|---|
| `sign_in_succeeded` | A sign-in. |
| `sign_in_failed` | A sign-in, or a check of the password, that was refused. |
| `signed_out` | A sign-out. |
| `sessions_ended` | Sessions were ended, by the user or by an administrator. |
| `password_changed` | A password was set or replaced. |
| `password_removed` | A password was removed. |
| `passkey_added` | A passkey was added. |
| `passkey_removed` | A passkey was removed. |
| `identity_linked` | An identity of an identity provider was linked. |
| `identity_unlinked` | Such an identity was unlinked. |
| `authenticator_added` | An authenticator app was set up. |
| `authenticator_removed` | An authenticator app was removed, by the user, by an administrator or by the operator. |
| `recovery_codes_created` | New recovery codes were made in place of the earlier ones. |
| `recovery_code_used` | A recovery code was used to sign in. |
| `display_name_changed` | The user changed their name. The event holds neither the old nor the new one. |
| `setup_link_issued` | A link to set up the first administrator account was issued. |
| `invite_issued` | An invite was issued. |
| `invite_revoked` | An invite was revoked. |
| `invite_used` | An account was made from an invite. |
| `reset_link_issued` | A link to reset a password was issued. |
| `reset_link_revoked` | Such a link was revoked. |
| `user_disabled` | An account was disabled. |
| `user_enabled` | An account was enabled again. |
| `user_deleted` | An administrator deleted an account. |
| `instance_setting_changed` | A setting of the instance was changed. |
| `provider_changed` | An administrator added, changed or removed an identity provider. |
| `library_connected` | An administrator connected a folder as a library. |
| `library_shared` | An administrator shared a library with everyone, after confirming the right to. |
| `library_unshared` | An administrator made a shared library that of one user. |
| `library_disconnected` | An administrator disconnected a library. |
| `data_exported` | An export of a user's data. |

A later release may add setting types, kinds of event, keys of `detail` and values of them, so a reader should accept
ones it does not know.

## What is never in it

The archive holds no password or password hash, no session or link token or the hash of one, no key of an
authenticator app, no recovery code or the hash of one, no public key or credential ID of a passkey, nothing of a
sign-in in progress at an identity provider, no client secret of a provider, and no secret setting in any form, neither
its value nor its encrypted form.

## Record and versions

Each export is recorded as a `data_exported` security event. The event is not in the archive that it records; a later
export lists it. New files may be added without a new version, so a reader should ignore files it does not know. The
version changes only for incompatible changes.

# Contracts: Accounts

## API

[openapi.yaml](./openapi.yaml) is the whole API as it is when the feature is complete. Each task first adds its
operations and schemas from there to `api/openapi.yaml`, then generates and implements them. When the feature is built,
`api/openapi.yaml` is the only description, and this copy is replaced by a pointer to it.

Every operation has one access class, and one without a class is refused:

| Class | Operations |
|---|---|
| Public | health, version, sign-in options and providers, password sign-in and its code step, inspecting a link |
| Anyone, with the session if there is one | passkey sign-in, completing a link, the browser steps of a provider sign-in |
| User | everything under `/api/v1/me`, sign-out |
| Administrator | everything under `/api/v1/admin` |

Errors are problem documents with a stable `code`; the enum of `Problem.code` lists them all.

Headers and cookies:

| Name | Purpose |
|---|---|
| `ToneSmith-Expected-User` | the user a page was loaded for; another signed-in user gives `409 other_user_signed_in` |
| `__Host-tonesmith_session` | the session |
| `__Host-tonesmith_sign_in`, `__Host-tonesmith_oidc_flow`, `__Host-tonesmith_oidc_invite` | bind a sign-in that waits for a code, a sign-in in progress at a provider and an opened invite to the browser |
| `Cf-Access-Jwt-Assertion` | the token of Cloudflare Access; read only when the external login is configured |
| `Retry-After` | with every `throttled` and `busy` answer |

## Command line

All commands need the configuration and a current schema. Exit codes: 0 done, 1 refused or failed, 2 wrong usage or
configuration. A command that issues a link writes the link, and nothing else, to standard output; a command that issues
none writes one line there that says what it did.

| Command | Effect |
|---|---|
| `tonesmith admin setup-link --email ADDRESS` | link for a configured administrator without an account |
| `tonesmith admin reset-link --email ADDRESS` | reset link for an existing account |
| `tonesmith admin enable-password-sign-in` | turns password sign-in on; repeating it changes nothing |
| `tonesmith admin remove-authenticator --email ADDRESS` | removes the authenticator app and ends the sessions |

## Configuration

All names have the prefix `TONESMITH_`.

| Variable | Default | Rule |
|---|---|---|
| `ENCRYPTION_KEYS` | required | `id:base64key`, comma-separated, 32 bytes each, IDs unique; the first encrypts |
| `ADMIN_EMAILS` | required | at least one plain address |
| `TRUSTED_PROXIES` | empty | networks in CIDR form |
| `SESSION_IDLE_TIMEOUT` | `336h` | 1 h to 720 h |
| `SESSION_ABSOLUTE_TIMEOUT` | `720h` | at least the idle timeout, at most 2160 h |
| `INVITE_TTL` | `168h` | 1 h to 720 h |
| `RESET_LINK_TTL` | `24h` | 15 m to 72 h |
| `PASSWORD_CHECKS` | `4` | 1 to 1000 |
| `EXTERNAL_AUTH` | empty | `cloudflare-access` or empty |
| `EXTERNAL_AUTH_TEAM`, `EXTERNAL_AUTH_AUDIENCE`, `EXTERNAL_AUTH_USERS` | required with the former | every address of `ADMIN_EMAILS` is among the users |

## Pages

| Address | Page | For |
|---|---|---|
| `/sign-in` | sign-in, with the code step and the messages of a failed provider sign-in | signed out |
| `/link#…` | completing a setup, invite or reset link | anybody with a link |
| `/settings/account`, `/security`, `/sessions`, `/identities` | one's own account | users |
| `/settings/admin/users`, `/identity-providers`, `/instance`, `/security-events` | administration | administrators |

`/settings` leads to the account, `/settings/admin` to the users. Signed out, any page leads to the sign-in and back.
Under the external login the security, sessions, identities, identity providers and instance pages do not exist.

## Archive

`tonesmith-export-YYYYMMDD.zip`, format `tonesmith-export`, version 1: `manifest.json`, `account.json`, `sessions.json`,
`identities.json`, `passkeys.json`, `settings.json`, `security-events.json`. `docs/DATA-EXPORT.md` describes every field.
New files may be added without a new version; a reader ignores files that it does not know.

## Metrics

`auth_sign_in_total` counts the attempts of the built-in login by `method` (`password`, `code`, `passkey`, `oidc`) and
`outcome` (`success`, `code_required`, `invalid_credentials`, `throttled`, `busy`, `refused`, `provider_unavailable`,
`error`; each method has those that apply). `jobs` counts the background jobs by kind and state, and
`jobs_collection_errors_total` the scrapes that could not read them. No label names a person.

# Research: Accounts

Each decision says what was chosen, why, and what was not. Versions are those the module files pin when the task lands.

## Password hashing

- **Decision**: Argon2id from `golang.org/x/crypto/argon2`, 64 MiB per hash, parameters stored with the hash, a hash
  with older parameters replaced at the next sign-in; a bound on the hashes computed at once.
- **Rationale**: Memory-hard, as principle V demands; maintained by the Go team; no cgo. The bound keeps a burst of
  sign-ins from taking all memory.
- **Alternatives**: bcrypt (not memory-hard, cuts at 72 bytes); scrypt (sound, fewer current recommendations); PBKDF2 of
  the standard library (not memory-hard).

## Password rules

- **Decision**: 12 to 256 characters and not among the 10,000 most common of that length, from a list in the binary
  (SecLists, MIT, named in `NOTICE`). No rules on kinds of characters.
- **Rationale**: Length and a block list help; composition rules do not.
- **Alternatives**: Asking an online service for leaked passwords (network, privacy); a strength meter (a dependency and
  a second opinion in the browser).

## Sessions

- **Decision**: 256 random bits in a `__Host-` cookie (`HttpOnly`, `Secure`, `SameSite=Lax`); the database keeps only the
  SHA-256 hash. Idle and absolute expiry. The user's status and administrator rights are read on every request.
- **Rationale**: Ending a session or disabling an account works at once; a copy of the database holds no usable token.
- **Alternatives**: Signed tokens without server state (cannot be ended); a session library (little to save, another
  schema).

## Requests from other sites and stale pages

- **Decision**: The existing cross-origin check and host check stay. In addition the web app names the user its page was
  loaded for in the header `ToneSmith-Expected-User` of every change, and of the data export, so that a page left open
  does not save another user's archive as one's own; another signed-in user gives `409`.
- **Rationale**: Tokens in forms solve what the browser's own headers solve already; they do not solve the account
  switch.

## Guessing

- **Decision**: Counters in the database per account and per client address (an IPv6 `/64` as one), an attempt reserved
  before the password is checked, blocks that double from 1 to 15 minutes. A browser in which the account was signed in
  before keeps an encrypted mark in a cookie and is counted apart from the account, by the session the mark was made in.
- **Rationale**: All instances share the counts, a restart keeps them, and simultaneous attempts cannot slip through.
  Without the mark, one wrong password in a quarter of an hour would keep the owner of a known address out for good.
- **Alternatives**: Counters in memory (lost and not shared); locking the account until an administrator acts (anybody
  could lock everybody out).

## Client address

- **Decision**: `X-Forwarded-For` is believed only from the networks in `TRUSTED_PROXIES`, read from the right.
- **Alternatives**: Believing it always (forgeable); a setting for the number of proxies (wrong as soon as a path
  differs).

## Authenticator app

- **Decision**: `github.com/authelia/otp` for time-based codes (6 digits, 30 seconds, one step of tolerance) and the QR
  code, made on the server. The last accepted step is stored, so a code works once. Ten recovery codes, stored as
  hashes. The key is an encrypted internal setting.
- **Rationale**: Principle V forbids writing the algorithm by hand; the library can report the matched step and is
  released regularly. Apache-2.0.
- **Alternatives**: `pquerna/otp` (does not report the step, so codes could be used twice); a QR library in the browser
  (one more dependency, and the key would pass through more code).

## Passkeys

- **Decision**: `github.com/go-webauthn/webauthn`, discoverable credentials, user verification required, no attestation.
  The relying party is the host of `PUBLIC_URL`; an IP address or a name without a dot has no passkeys, except
  `localhost`. Ceremonies are stored on the server, work once and for 5 minutes. The browser side uses its own JSON
  helpers without a library.
- **Rationale**: The standard has too many checks to write by hand; this is the maintained Go library. BSD-3-Clause.
- **Alternatives**: Passkeys as a second factor only (the password would stay the weak part); a hosted service.
- **Tests**: `github.com/descope/virtualwebauthn` (MIT) plays the device in Go tests; the end-to-end tests use the
  browser's virtual authenticator.

## OpenID Connect

- **Decision**: `github.com/coreos/go-oidc/v3` with `golang.org/x/oauth2`: authorization code flow, PKCE S256, state and
  nonce; flows stored on the server for 10 minutes and bound to the browser by a cookie, linking also to the session.
  Asymmetric signatures only. Discovery cached for an hour and a failed one remembered for 5 s, requests with a 10 s
  limit and up to 3 tries (the code exchange: one). Identity is issuer and subject. The issuer and
  the authorization, token and key endpoints that discovery names must be HTTPS addresses with a host and without
  credentials; a fetch of discovery or keys follows at most 3 redirects, to such addresses only. A token with several audiences, or with an `azp`, must have our client ID as
  `azp`. A token must say when it was issued, and neither that nor `nbf` may be more than 5 minutes ahead.
- **Rationale**: Both are the established libraries for this in Go. Apache-2.0 and BSD-3-Clause.
- **Alternatives**: Linking by email address (whoever controls a provider could take over any account); SAML (no
  demand); a full identity server beside ToneSmith (the constitution allows no companion service).
- **Tests**: a provider inside the test process (`internal/testutil/fakeoidc`) signs real tokens.

## Cloudflare Access

- **Decision**: `internal/cfaccess` checks `Cf-Access-Jwt-Assertion` on every request: RS256, the team's issuer, the
  audience, expiry and an email address, with keys fetched from the team's address and kept for up to a day while it
  cannot be reached. The people are listed in the configuration.
- **Rationale**: The plain email header could be written by anybody who reaches the service. The list in the
  configuration holds even when the policy in Access is wrong. `go-jose`, already needed by `go-oidc`, reads the token.
- **Alternatives**: Trusting the network path alone; a general "trusted header" login (easy to configure unsafely).

## Secrets at rest

- **Decision**: AES-256-GCM of the standard library with keys from `ENCRYPTION_KEYS`; scope, owner and name of the
  setting are authenticated with the value. A check value per key ID in the database reveals a wrong key at start.
- **Rationale**: No dependency, and a value cannot be moved to another setting.
- **Alternatives**: `pgcrypto` (keys would travel to the database); an external key service (a companion service).

## Settings

- **Decision**: A registry in code declares each setting (key or key pattern, scope, type, limits, default, whether
  secret or internal, and optionally a rule for a text with a form of its own); one table stores the values. Other
  packages attach guards, which may refuse a change, and effects, which run in its transaction. The mechanism is
  complete on purpose, although the accounts use only part of it.
- **Rationale**: Principle IV splits instance and user settings; a declaration gives validation, API, encryption and
  export at once.
- **Alternatives**: A column per setting (a migration for each); a schema of JSON documents (validation twice).

## Background jobs

- **Decision**: River on the same PostgreSQL, its schema vendored as a goose migration, `cleanup_expired` hourly and
  `reencrypt_secrets` when a start needs it.
- **Rationale**: Jobs survive restarts, one of several instances does each, and no further service is needed. Later
  features need jobs as well. MPL-2.0 covers River's own files only: using the module leaves ToneSmith under MIT, and
  the vendored schema keeps its notice and is named in `NOTICE`.
- **Alternatives**: A ticker with an advisory lock (enough for the cleanup, not for retries, queues and metrics);
  Redis-based queues (another service).

## Links

- **Decision**: 256 random bits in the fragment of the address, only the hash stored, one open link per purpose and
  person enforced by an index.
- **Rationale**: A fragment does not reach the server's or a proxy's log.
- **Alternatives**: A token in the path or query (logged); signed links without storage (cannot be revoked).

## Export

- **Decision**: One ZIP archive of JSON files with a manifest and a version, built in memory from one snapshot of the
  database.
- **Rationale**: A failure can still be answered as an error, not a cut-off file, only a finished archive is recorded as
  an export, and no transaction waits for a slow client. The data of one account is small; a feature that adds large
  files decides this again.
- **Alternatives**: CSV (nested data does not fit); a job that prepares a file (needless for this amount of data).

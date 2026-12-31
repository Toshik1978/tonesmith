# Threat model: ToneSmith
<!-- threat-model-format: 1 -->

Who can attack ToneSmith, which rules must hold and where the code enforces them, and which findings are wanted. It is for
whoever reviews a change or audits the code; what the service protects and what it does not cover is in
[SECURITY](SECURITY.md). A change that moves or alters a rule updates it here. Approved by the owner on 2026-12-27, with the
libraries on 2026-12-30, and songs, adding files and sending them in pieces on 2026-12-31.

## System
ToneSmith is a self-hosted, multi-user web application: one Go binary that serves a JSON API and an embedded Vue
single-page app, with PostgreSQL as its only store. It holds accounts: password, authenticator app (TOTP), passkeys,
OpenID Connect sign-in, invites, reset links, sessions, administration, settings, export, security events. It also reads
the libraries, folders of the server that an administrator connects for a user or for everyone, and delivers their files.
It keeps the songs of each user, with links and search sites, and writes the files that a user adds to a song into a
folder of that user for which an administrator allowed it.
It runs behind a TLS-terminating reverse proxy, or behind Cloudflare Access as the only login. One operator runs it.
It may be reachable from the internet. It may later be a hosted multi-tenant service.
Tests, `internal/testutil`, `web/e2e` and `web/src/testing` do not ship.

## Principals
- P1 Anonymous client: anyone who can reach the listener. Controls: requests, headers, cookies, bodies. Trusted for: nothing.
- P2 Other website: a page that a signed-in user visits. Controls: cross-site requests and navigations, DNS of its own
  name. Trusted for: nothing.
- P3 Holder of a one-time link: controls the token of a setup, invite or reset link. Trusted for: the one account it names.
- P4 Signed-in user. Controls: own account data, names, passkey answers, songs, links, search sites, names and contents of
  the files that they add. Trusted for: their own data only.
- P5 Holder of a stolen or unattended session of a user. Trusted for: nothing that needs a recent sign-in.
- P6 Identity provider, and a person with an identity there. Controls: discovery, keys, token answers, claims. Trusted
  for: the identities of its own issuer.
- P7 Administrator, named by `ADMIN_EMAILS`. Trusted for: managing accounts, instance settings and which folders are
  connected for whom, though these operations can be misused to get at the data of a user (N17). Not trusted to read a
  stored secret, or to reach that data in any other way.
- P8 Holder of a leaked copy of the database. Trusted for: nothing; has no `ENCRYPTION_KEYS`.
- P9 Operator: controls the environment, the database and the command line. Fully trusted.
- P10 Contributor who opens a pull request. Controls: the code CI runs. Trusted for: nothing.

## Assets
- A1 User accounts and sessions: takeover gives the account's data and, for an administrator, the instance.
- A2 Stored credentials: password hashes, TOTP keys, recovery codes, link tokens, client secrets of providers.
- A3 Data of a user, private from other users and from administrators, the files and entries of their libraries and their songs, links and search sites included.
  What is in a library that an administrator shares is for every user to read, and for administrators to change.
  For what administrators can reach by documented operations see [SECURITY](SECURITY.md#what-an-administrator-can-reach).
  The files in a connected folder stay byte for byte what they are.
- A4 Availability of sign-in for all users.
- A5 Release image and CI credentials.

## Wanted
- W1 A person gets a session of an account that is not theirs, by any sign-in path. Where: S1, S2, S3, S4. Why: A1.
- W2 A user or an administrator reads or changes data of another user outside the documented admin operations. Where: S5, S6,
  S10, S11. Why: A3.
- W3 A user who is not in `ADMIN_EMAILS` performs an admin operation. Where: S1, S6. Why: A1.
- W4 A session, link, code, flow, passkey or identity is accepted after it was ended, used, expired or rebound, races
  included. Where: S2, S3, S4, S5. Why: A1.
- W5 A sensitive change passes without the recent sign-in, code or password that it needs. Where: S5. Why: P5.
- W6 A secret is readable in an answer, a log, an error, an export or a leaked database. Where: S2, S5, S6, S7. Why: A2.
- W7 One anonymous client, with few requests, stops sign-in for others or exhausts the process. Where: S1, S2, S3. Why: A4.
- W8 An untrusted contributor or dependency changes a release or gets a CI credential. Where: S9. Why: A5.
- W9 By adding a file, a user or another program that writes to the folder makes ToneSmith change, replace or delete a file
  that is there, or write outside of the folder where that user may add files. Where: S10, S11. Why: A3.

## Not wanted
- N1 What the operator can do with the environment, database or command line.
  Reason: users trust the operator. Source: `docs/SECURITY.md`, constitution.
- N2 A missing general rate limit, other than on failed sign-ins and on passkey and provider sign-ins in progress.
  Reason: documented as not covered. Source: `docs/SECURITY.md`, What is not covered.
- N3 Unencrypted database, backups, and traffic between the proxy and the service.
  Reason: documented as not covered. Source: `docs/SECURITY.md`.
- N4 The metrics listener has no authentication.
  Reason: the operator must not publish it. Source: `docs/SECURITY.md`, What the operator must do.
- N5 With Cloudflare Access: whoever controls Cloudflare or its identity provider can sign in as any user, and an open
  browser can delete the account without a password. Reason: documented. Source: `docs/SECURITY.md`.
- N6 A corner case that does not happen in real use and that nobody gains from causing on purpose.
  Reason: do not overcomplicate. Source: constitution, principle VIII. A case that somebody would cause on purpose, to
  get at an account or at data, is wanted.
- N7 One client that uses up the shared limits of its own network address: failed sign-ins, open passkey or provider
  sign-ins, also when another website makes a visitor do it, or one IPv6 /64 of many. Reason: no account or data is
  reached, and the limit for each account holds. Source: owner, 2026-12-27.
- N8 Load that a signed-in user causes on purpose: the password checks, open passkey additions, the size of their own
  export, their Library included. Reason: invited people, no account or data is reached. Source: owner, 2026-12-27 and
  2026-12-30.
- N9 Load that a provider configured by an administrator causes with its answers. Reason: it can sign in as its linked
  users anyway. Source: owner, 2026-12-27.
- N10 Many provider sign-ins that wait for a slow provider at once. Reason: see N2. Source: owner, 2026-12-27.
- N11 More security events about refused sign-ins than one for each block. Reason: noise only. Source: owner, 2026-12-27.
- N12 Control characters in log values that act only on the terminal of a reader. Reason: the stored entries stay
  intact. Source: owner, 2026-12-27.
- N13 With Cloudflare Access: load that a client causes who reaches the service around Cloudflare. Reason: the operator
  must prevent that. Source: `docs/SECURITY.md`, What the operator must do.
- N14 Spellings that `scripts/test-workflow-permissions.sh` misses. Reason: a change can edit the script; the review
  protects. Source: owner, 2026-12-27.
- N15 A checkout of a foreign branch runs its version of the Git hooks. Reason: documented; read it first. Source:
  `CONTRIBUTING.md`, owner, 2026-12-27.
- N16 A sign-in at a provider that ignores `max_age` and reports no `auth_time` counts as recent. Reason: documented as
  not covered. Source: `docs/SECURITY.md`, owner, 2026-12-27.
- N17 An administrator gets at the data of a user by a documented operation: by connecting the folder of their library
  anew, with a reset link, or through an identity provider that the administrator runs. Reason: documented; users trust
  the administrators. Source: `docs/SECURITY.md`, What an administrator can reach, owner, 2026-12-30.
- N18 The database of a Calibre library (`metadata.db`) that was made to do harm takes all memory or crashes the service.
  This is about these databases only; for PDFs and e-books see N19. Reason: documented; a Calibre library is connected
  only when everyone who can write to it is trusted. Source: `docs/SECURITY.md`, What is not covered, owner, 2026-12-30.
- N19 A PDF or e-book that was made to do harm takes up to about 2.3 GB of memory while its title or cover is read, or
  stops a service whose memory limit is smaller. One that takes clearly more, or of which several are read at once, is
  wanted. Reason: documented; only trusted people put files into a connected folder. Source: `docs/SECURITY.md`, What
  is not covered, owner, 2026-12-30.

## Validation
- V1 A finding names the principal, the request or state that they control, and the path in the code to the result.
- V2 A finding names the real situation in which it does harm (constitution, principle VIII).
- V3 A race names the two transactions and the lock or condition that is missing.
- V4 A defect is also a place where the code does not do what `docs/SECURITY.md` or `docs/AUTHENTICATION.md` says.

## Surfaces
### S1 HTTP entry: middleware, routing, access classes
- paths: `internal/httpapi/*.go`, `api/**`, `internal/observability/*.go`
- reached by: P1, P2, P4, P7
- input: method, path, `Host`, `Origin`, `Sec-Fetch-Site`, `X-Forwarded-For`, cookies, body
- invariants:
  - I1 An operation without an access class is refused. Enforced: `internal/httpapi/access.go` `operationAccess`, `internal/httpapi/middleware_auth.go` `sessionMiddleware`.
  - I2 Administrator rights are evaluated for each request from the configured list. Enforced: `internal/httpapi/middleware_auth.go` `identify`.
  - I3 `X-Forwarded-For` is believed only from trusted proxies, read from the right. Enforced: `internal/httpapi/clientip.go` `clientIPResolver`.
  - I4 A change that names another user than the signed-in one is refused. Enforced: `internal/httpapi/middleware_auth.go` `refusalOf`.
  - I18 An administrator operation that gives lasting access needs a recent sign-in with the built-in login. Enforced: `internal/httpapi/recent.go` `requireRecentSignIn`.
  - I19 A request is checked only up to its first error, so a hostile body costs no more than a valid one. Enforced: `internal/httpapi/validation.go` `newContract`.
  - I20 No `GET` does anything for its caller but the two steps of a sign-in at a provider. Any request may note the use
    of the session or mark the browser, and with Access the first one of a person opens their account. One that reads songs
    may note when a song was opened and bring the songs in line with the files. Enforced: `api/openapi.yaml`, review.
  - I35 A body has at most 1 MiB, and a piece of a file, or a file that is read for title and artist, 20 MB. A file that
    is added has at most 500 MB in all and is not held in memory, and at most four of those that are read are at once.
    Enforced: `internal/httpapi/middleware.go` `limitBodies`, `internal/httpapi/songs_files.go` `maxFileOf`,
    `StartSongUpload`, `internal/songs/uploads.go` `Receive`, `internal/songs/files.go` `FileFacts`.
- sinks: every domain operation, cookies, logs
### S2 Password sign-in, code step, sessions, throttle
- paths: `internal/auth/*.go`
- reached by: P1, P4, P5
- input: email address, password, TOTP and recovery codes, session cookie
- invariants:
  - I5 The database keeps only hashes of session tokens. Enforced: `internal/auth/sessions.go` `hashToken`.
  - I6 Attempts are counted before the password is checked. Enforced: `internal/auth/throttle.go` `Reserve`.
  - I7 A code works once. Enforced: `internal/auth/authenticator.go` `CheckCodeIn`, `internal/auth/recovery.go` `UseRecoveryCodeIn`.
  - I21 Setting up an authenticator app, and changing or removing a way to sign in, ends the other sessions of the user. Enforced: `internal/auth/account.go` `EndOtherSessions`.
  - I22 A block of an account does not refuse a browser in which it was signed in before, and that browser has a count of
    its own, one for each session. Enforced: `internal/auth/knownbrowser.go` `KnownBrowsers`, `internal/auth/throttle.go` `attemptBuckets`.
- sinks: session creation, argon2id memory, `auth_throttle`
### S3 OpenID Connect
- paths: `internal/oidc/*.go`
- reached by: P1, P2, P4, P6, P7
- input: `state`, `code`, discovery documents, ID tokens, provider configuration
- invariants:
  - I8 An identity is found by issuer and subject, never by email. Enforced: `internal/oidc/flows.go` `signInLinked`.
  - I9 A flow finishes only in the browser that holds its state cookie. Enforced: `internal/oidc/flows.go` `take`.
  - I23 Disabling or deleting a provider ends the sessions of its linked users, but not that of the acting administrator. Enforced: `internal/oidc/providers.go` `endSessionsThrough`.
- sinks: outbound HTTPS requests, session creation, identity links
### S4 Passkeys
- paths: `internal/passkey/*.go`
- reached by: P1, P4
- input: WebAuthn answers, passkey names
- invariants:
  - I10 A ceremony is stored on the server and used once. Enforced: `internal/passkey/signin.go` `finishSignIn`.
- sinks: session creation, stored credentials
### S5 Accounts, links, export
- paths: `internal/accounts/*.go`, `internal/export/*.go`, `internal/names/*.go`, `internal/keyset/*.go`
- reached by: P3, P4, P5, P7
- input: link tokens, names, ids of users
- invariants:
  - I11 A link is claimed once. Enforced: `internal/accounts/links.go` `claimLink`.
  - I12 The last administrator with an active account stays. Enforced: `internal/accounts/admin.go` `lockForRemoval`.
  - I24 An invite or reset link ends when its issuer loses the right to issue it, and a reset link when the password of its
    user changes. Enforced: `internal/accounts/links.go` `issue`, `requireIssuer`, `internal/auth/account.go` `revokeLinks`.
- sinks: account creation and deletion, password replacement, archive
### S6 Settings, secrets, security events
- paths: `internal/settings/*.go`, `internal/secrets/*.go`, `internal/securitylog/*.go`, `internal/config/*.go`
- reached by: P4, P7, P8
- input: setting keys and values
- invariants:
  - I13 A user reaches only settings of their own scope. Enforced: `internal/settings/service.go` `authorize`.
  - I14 A ciphertext is bound to its owner and key. Enforced: `internal/secrets/keyring.go` `associatedData`.
  - I25 The security events of a deleted account keep its ID and lose its address. Enforced: `internal/accounts/delete.go` `deleteAccount`.
- sinks: encrypted values, instance configuration
### S7 Storage and jobs
- paths: `internal/store/**`, `internal/jobs/*.go`, `internal/app/*.go`, `cmd/tonesmith/*.go`
- reached by: P1, P4, P8
- input: values from the domain packages
- invariants:
  - I15 Queries take values as parameters. Enforced: `internal/store/queries` with sqlc.
- sinks: PostgreSQL
### S8 Cloudflare Access login and web app
- paths: `internal/cfaccess/*.go`, `web/src/**`, `web/*.ts`
- reached by: P1, P2, P4
- input: Access token, API answers, link tokens in URL fragments, return addresses
- invariants:
  - I16 With Access, every request but the probes needs a valid token. Enforced: `internal/httpapi/external.go` `externalGuard`.
- sinks: account creation, navigation, DOM
### S9 Build and release
- paths: `.github/**`, `Dockerfile`, `scripts/**`, `Taskfile.yml`
- reached by: P10
- input: pull request content, tags, downloaded tools
- invariants:
  - I17 A release needs a successful CI run on the tagged commit. Enforced: `scripts/require-ci.sh`.
  - I26 Workflows name actions by commit. Enforced: `.github/workflows/*.yml`, review.
- sinks: registry, GitHub release
### S10 Libraries
- paths: `internal/library/**`, `internal/httpapi/library*.go`, `internal/httpapi/admin_libraries.go`
- reached by: P4, P7
- input: ids of entries, files and libraries, searches, texts and corrections of entries, paths of folders to sort, names and contents of the files in a library, the database of a Calibre library
- invariants:
  - I27 A user reaches only files of their own libraries and of shared ones; any other is as one that does not exist. Enforced: `internal/store/queries/library.sql` `GetFile`.
  - I28 Only regular files within a connected folder below `LIBRARY_ROOTS` are opened, for reading, also when a link
    changes meanwhile. Enforced: `internal/library/read.go` `openFolder`, `internal/library/scan/scan.go` `OpenFile`.
    So are the files that the database of a Calibre library names. That database itself is opened by its path; one that is
    a link is refused just before. Enforced: `internal/library/calibre.go` `hasDatabase`, `list`.
  - I29 A file runs no script in the origin of the app: its type comes from a short list by its ending, anything else is
    an attachment, and its policy allows only media of the instance. Enforced: `internal/httpapi/library_files.go`
    `shownType`, `fileSecurityPolicy`. A cover is shown only as an image of four types, by its first bytes. Enforced:
    `internal/httpapi/library_covers.go` `shownImageType`.
  - I30 Names and contents of files are not logged. Enforced: `internal/library/files.go` `Open`, `internal/library/covers.go` `Read`, `internal/httpapi/library_files.go` `sentContent`,
    and for a file that is added `internal/library/add.go` `Add`.
    Nor are the names and tags in the database of Calibre, or the folder that an administrator asks about. Enforced:
    `internal/library/calibre.go` `kindOfError`.
  - I31 A user sorts and changes only what is theirs, and only an administrator what is shared; files are joined only to
    an entry of the owner of their library. A path to sort is compared with the known files and never opened. Enforced:
    `internal/library/placements.go` `lockToDecide`, `whyNotToDecide`, `isKnown`, and for what is in a folder and which
    songs it would make `internal/library/preview.go` `filesToDecide`, `internal/library/changes.go` `changeable`,
    `internal/store/queries/library.sql` `LockEntryToJoin`. Equal books that a reading joins are of one owner, or both
    shared. Enforced: `internal/store/queries/library.sql` `ListBooksToCompare`.
  - I32 A library is shared only after the administrator confirmed the right to; who did and when is stored, with a
    security event. Enforced: `internal/library/libraries.go` `Connect`, `internal/library/audience.go` `changeAudience`.
  - I33 An administrator is shown no name or content of a file in the library of another user, and cannot share it or
    give it to somebody else. The tags in a Calibre library are shown to administrators, and to nobody else. Enforced: `internal/library/audience.go` `changeAudience`, `internal/store/queries/library.sql` `GetFile`.
  - I34 Nothing private goes along when the audience of a library changes: its entries, corrections, decisions and missing
    files are deleted, and files of other libraries stay with their owner. Enforced: `internal/library/filing.go` `fileAnew`.
    An entry that stays shared has nothing more of what Calibre said. Enforced: `internal/library/shelving.go` `letGo`.
  - I36 A file is added only by the user of a plain folder that is theirs alone and for which an administrator allowed it,
    which is recorded. Another audience ends that. Enforced: `internal/library/add.go` `accepting`, `store`,
    `internal/library/audience.go` `tryAdding`, `setAccepting`, `internal/store/queries/library.sql`
    `ListLibrariesToAddTo`, `SetLibraryAudience`, and the constraint `libraries_accepts_files_check`.
  - I37 Writing stays in the connected folder: it goes through `os.Root`, each folder on the way stays open, and a link in
    the place of one is refused. Enforced: `internal/library/scan/write.go` `enter`, `step`.
  - I38 The names of a new file and of folders that are made for it are made safe; a folder that is there keeps its name.
    Only a tab, track, video or document is taken. Enforced: `internal/library/layout/names.go` `SafeFolderName`,
    `KnownFolderName`, `SafeFileName`, `internal/library/add.go` `placeFor`.
  - I39 Nothing that is there is changed or replaced: a file is made only under a new name, and gets its final name by a
    hard link, which fails when the name is taken. Only unfinished files of ToneSmith, and empty folders that it made for
    the file, are removed. Enforced: `internal/library/scan/write.go` `add`, `giveName`, `removeMade`, `RemoveUnfinished`.
  - I40 A file that is not complete never has its final name, but one that a reading ignores. Enforced:
    `internal/library/scan/write.go` `add`, `unfinishedName`, `internal/library/scan/scan.go` `visit`.
- sinks: files of the server, new files and folders in connected folders, answers in the origin of the app, logs
### S11 Songs
- paths: `internal/songs/**`, `internal/httpapi/songs*.go`, `web/src/components/songs/**`
- reached by: P4
- input: ids of songs, entries, links and libraries, titles, artists, notes, addresses, searches, names and contents of
  files that are added
- invariants:
  - I41 A user reaches only their own songs, links and search sites; any other is as one that does not exist. Enforced:
    `internal/store/queries/songs.sql`, where every query of songs names the user, such as `GetSong`, `OpenSong`.
  - I42 Only entries that the user may see are attached or shown. Enforced: `internal/store/queries/songs.sql`
    `FindEntryForSong`, `ListEntriesOfSongs`, `ListFilesOfSongs`.
  - I43 Links and search sites are `http` or `https` addresses with a host and without a user name, and the words of a
    search do not decide which site is opened. Enforced: `internal/songs/invalid.go` `checkAddress`,
    `internal/songs/sites.go` `checkSiteAddress`, and once more in the browser
    `web/src/components/songs/addresses.ts` `webAddress`, `siteAddress`.
  - I44 They open in a new tab without a referrer and without a hold on the app, and the service never contacts them.
    Enforced: `web/src/components/songs/SongLink.vue`, `web/src/components/songs/SiteLinks.vue`, review.
  - I45 Titles, artists, notes, addresses and names of files are not logged. Enforced: `internal/songs/invalid.go`
    `InvalidError`, `internal/songs/uploads.go` `logged`, `tryAdding`, `internal/httpapi/songs_files.go`
    `uploadProblem`.
  - I46 An upload is reached only by the user who started it. It ends, and its unfinished file goes, when it is stopped,
    when nothing came for 15 minutes, and when the service stops. Enforced: `internal/songs/uploads.go` `find`, `Stop`,
    `expire`, `Close`.
- sinks: PostgreSQL, new files through S10, addresses that the browser opens

## Global invariants
- G1 Passwords, tokens and secrets are not in logs, errors or answers, except where one is shown once. Enforced: `internal/config/secret.go`, `internal/oidc/verifier.go` `LogValue`, `internal/store/db.go` `ErrDatabaseURL`.
- G2 A change and its security event are in one transaction. Enforced: `internal/securitylog/securitylog.go` `Record`.

# Tasks: Accounts

**Input**: Design documents from `/specs/001-accounts/`

**Prerequisites**: plan.md, spec.md, research.md, data-model.md, contracts/, quickstart.md

**Tests**: There are no separate test tasks. Every task is implemented test-first: write its tests, see them fail for the
expected reason, then write the code (constitution, principle I).

**Organization**: Tasks are grouped by user story. Each phase leaves a working, green service.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: can run in parallel (different files, no dependency on an unfinished task)
- **[Story]**: the user story of spec.md that the task belongs to

## Rules for every task

- An operation of the API is taken from `specs/001-accounts/contracts/openapi.yaml` into `api/openapi.yaml` first, then
  `task generate`, then the handler with its access class in `internal/httpapi/access.go`. Only the operations, schemas
  and problem codes that the task implements are added.
- Every new path to a user's data has a test that another user, and an administrator, cannot use it (SC-004).
- An action and its security event are stored in one transaction.
- The task updates the documents in `docs/` and `NOTICE` that it makes untrue, and adds a new dependency only when its own
  code uses it.

---

## Phase 1: Setup

**Purpose**: The configuration and tools that everything else needs

- [x] T001 Read and validate the account settings of the configuration in `internal/config/config.go`, `secret.go` and `validate.go`
  - The variables of contracts/README.md "Configuration" except the `EXTERNAL_AUTH*` ones; all problems reported together, no secret value shown.
  - `.env.example` gets a made-up key and `admin@example.com`; `scripts/e2e.sh` and `scripts/smoke-image.sh` a throwaway key per run and administrators; `docs/CONFIGURATION.md` the table.
- [x] T002 [P] Page cursors for lists in `internal/keyset/keyset.go`
  - Time and ID of the last row as an opaque string; a cursor that is not one of ours is refused.
- [x] T003 [P] Client address behind trusted proxies in `internal/httpapi/clientip.go`
  - `X-Forwarded-For` only from `TRUSTED_PROXIES`, read from the right; one warning when it comes from elsewhere.

**Checkpoint**: The service starts with the new configuration and behaves as before.

---

## Phase 2: Foundational

**Purpose**: Schema, encryption, settings, security events and jobs, which every story uses

**⚠️ CRITICAL**: No user story can begin until this phase is complete

- [ ] T004 Job queue schema in `internal/store/migrations/00002_river.sql`
  - River's own migration steps as research.md "Background jobs" says, with the MPL notice, an entry in `NOTICE`, and exclusions in `.editorconfig-checker.json`, `sonar-project.properties` and the whitespace check for the vendored file.
- [ ] T005 Accounts schema in `internal/store/migrations/00003_accounts.sql`, with schema tests in `internal/store/*_schema_test.go`
  - All tables of data-model.md with their keys, cascades, checks and indexes. The schema holds: `users.email`, `users.status`, `one_time_links.purpose`, `one_time_links.token_hash`, `sessions.token_hash`, `started_sign_ins.token_hash`, `recovery_codes.code_hash`, `passkeys.credential_id`, `passkey_ceremonies.intent`, `identity_providers.slug`, `external_identities.issuer`, `external_identities.subject`, `external_identities.provider_id`, `oidc_flows.intent`, `settings.scope`, `settings.key`, `settings.value`, `settings.ciphertext`, `key_checks.key_id`, `security_events.kind`, `auth_throttle.bucket`, `recorded_refusals.subject`, each as `data-model.md` defines it.
  - Queries are written with the task that uses them, in `internal/store/queries/`.
- [ ] T006 Store helpers for constraint violations, users deleted meanwhile and repeated transactions in `internal/store/errors.go` and `internal/store/tx.go`
- [ ] T007 Keyring and encryption in `internal/secrets/keyring.go`
  - AES-256-GCM, bound to scope, owner and name of the setting; the first key encrypts, all decrypt.
- [ ] T008 Check of the keys at start in `internal/secrets/keycheck.go` and `internal/store/keychecks.go`, called from `internal/app/app.go` before any listener opens
  - `key_checks.key_id` and `key_checks.canary` of data-model.md; a wrong key, or a missing one that secrets use, stops the start and names the ID (FR-049). Mock in `internal/secrets/secretsmock` through `Taskfile.yml`.
- [ ] T009 Security events in `internal/securitylog/securitylog.go`, `internal/store/queries/security_events.sql`
  - Recording inside the caller's transaction with the correlation ID; the kinds are `security_events.kind` of data-model.md, held to the schema by a test; `security_events.detail` of data-model.md holds no personal data and no secret.
- [ ] T010 Declared settings in `internal/settings/registry.go`
  - Scopes, types (text, yes/no, whole number, choice, secret), limits, defaults, key patterns, internal settings (FR-045, FR-047); the declarations of data-model.md "settings, key_checks" (FR-048).
- [ ] T011 Reading, storing, resetting and storing several settings at once in `internal/settings/service.go`, `putall.go`, `guard.go` and `internal/store/queries/settings.sql`
  - Guards and effects run in the transaction of the change (FR-046); a change of an instance setting is a security event without the value of a secret.
- [ ] T012 Job runner in `internal/jobs/jobs.go`, `correlation.go`, `failures.go` and `metrics.go`, started and stopped in `internal/app/app.go` and `shutdown.go`
  - Correlation ID per job, failures logged once, the metrics of contracts/README.md, a graceful stop within `SHUTDOWN_TIMEOUT`; `.golangci.yml` lets `internal/jobs` import the driver.
- [ ] T013 Hourly job `cleanup_expired` in `internal/jobs/cleanup.go` and its queries
  - Everything with an expiry in data-model.md, `recorded_refusals.period_ends_at`, `auth_throttle.window_started_at`, and events older than 180 days (FR-044, FR-053).
- [ ] T014 Access classes and the leak audit: `internal/httpapi/access.go`, `internal/testutil/leakaudit.go`, `contract.go` and `fixtures.go`
  - Every operation has a class, one without is refused, a test holds the table to the document both ways; the audit knows the new cookies and secrets (FR-057, SC-007).

**Checkpoint**: The service starts only with its keys, runs its jobs and serves what it served before.

---

## Phase 3: User Story 1 - The first administrator gets in (Priority: P1) 🎯 MVP

**Goal**: A setup link from the command line, an account, sign-in, sign-out

**Independent Test**: On an empty instance, print the link, complete it, sign out and sign in again

- [ ] T015 [P] [US1] Password rules and hashing in `internal/auth/password.go` with `internal/auth/commonpasswords.txt.gz`
  - FR-007, FR-010; `password_credentials.hash` of data-model.md; research.md "Password hashing" and "Password rules"; the list is named in `NOTICE`.
- [ ] T016 [P] [US1] Sessions and their cookie in `internal/auth/sessions.go` and `cookie.go`
  - `sessions.token_hash`, `sessions.last_used_at`, `sessions.user_agent`, `sessions.idle_expires_at` and `sessions.absolute_expires_at` of data-model.md (FR-011).
- [ ] T017 [US1] Throttling of failed sign-ins in `internal/auth/throttle.go` and `internal/store/queries/auth_throttle.sql`
  - FR-009, SC-006; `auth_throttle.bucket`, `auth_throttle.failures` and `auth_throttle.blocked_until` of data-model.md; attempts at the same moment cannot pass together.
- [ ] T018 [US1] Password sign-in in `internal/auth/signin.go` and `refusals.go`, with the sign-in metric in `internal/observability/signins.go`
  - One answer and equal work for each kind of failure (FR-008), repeated refusals recorded in bounded number (FR-043, `recorded_refusals.subject` of data-model.md), older hashes replaced; the metric of contracts/README.md (FR-058).
- [ ] T019 [US1] Administrators and setup links in `internal/accounts/admins.go`, `users.go` and `links.go`
  - Issue, inspect and complete a setup link; `one_time_links.purpose`, `one_time_links.token_hash`, `one_time_links.expires_at`, `users.email` and `users.display_name` of data-model.md; one of two simultaneous completions wins (FR-001 to FR-003, FR-005, FR-006).
- [ ] T020 [US1] Command `tonesmith admin setup-link` in `cmd/tonesmith/admin.go` and `task dev:setup-link` in `Taskfile.yml`
  - Output and exit codes of contracts/README.md "Command line".
- [ ] T021 [US1] Session middleware, access check and expected user in `internal/httpapi/middleware_auth.go` and `security.go`
  - User status and administrator rights read on every request; `ToneSmith-Expected-User` (FR-015); the present checks of host and origin hold for the new operations (FR-016); no-store on answers.
- [ ] T022 [US1] Operations to sign in and out, inspect and complete a link, and read `Me`, in `internal/httpapi/auth.go`, `links.go`, `me.go` and `problem.go`
  - `signIn`, `signOut`, `getSignInOptions`, `inspectLink`, `completeLink`, `getMe`; `busy` and `throttled` with `Retry-After`.
- [ ] T023 [US1] Session state of the web app in `web/src/composables/useSession.ts`, `useSessionEnded.ts`, `returnPath.ts`, `web/src/api/expectedUser.ts` and the guards of `web/src/router.ts`
  - Signed out, any page leads to the sign-in and back; an ended session or another user is said on the open page.
- [ ] T024 [US1] Sign-in page `web/src/pages/SignIn.vue` and link page `web/src/pages/LinkComplete.vue`
  - Follow docs/DESIGN.md; the token of a link leaves the address bar once it is read.
- [ ] T025 [US1] Account menu in `web/src/components/TopBar.vue` and the web app's frame in `web/src/App.vue`
  - Shows whose account it is, the theme and sign-out (FR-054).
- [ ] T026 [US1] End-to-end tests of setup, sign-out and sign-in in `web/e2e/accounts.spec.ts` with `global-setup.ts`, `signUp.ts` and `database.ts`; first version of `docs/AUTHENTICATION.md`, "First administrator" in `docs/DEPLOYMENT.md`

**Checkpoint**: An administrator can set up an account and sign in.

---

## Phase 4: User Story 2 - Administrators decide who has an account (Priority: P1)

**Goal**: Invites, reset links, and disabling, enabling, signing out and deleting users

**Independent Test**: Invite a person, let them join, reset their password, disable, enable and delete them

- [ ] T027 [US2] Invites in `internal/accounts/invites.go`
  - Issue, list, revoke and complete (FR-004, FR-005); `one_time_links.email` of data-model.md.
- [ ] T028 [US2] Reset links in `internal/accounts/reset.go`
  - Issue, revoke, complete; every session of the user ends (FR-013); `one_time_links.user_id` of data-model.md.
- [ ] T029 [US2] User administration in `internal/accounts/admin.go`
  - Disable, enable, end sessions, delete; `users.status` of data-model.md; the last active administrator is kept, also in races (FR-041); the order of locks of data-model.md.
- [ ] T030 [US2] Command `tonesmith admin reset-link` in `cmd/tonesmith/admin.go`
- [ ] T031 [US2] Operations on users, invites and reset links in `internal/httpapi/admin_users.go`
  - The `adminListUsers` … `adminRevokeInvite` operations; administrators only, account data only (FR-039, FR-040); client address with each event.
- [ ] T032 [US2] Settings frame `web/src/pages/settings/SettingsLayout.vue` and Users page `web/src/pages/admin/Users.vue` with `web/src/components/DetailDialog.vue`, `admin/UserDialog.vue` and `admin/ShownOnceLink.vue`
  - `/settings/admin` opens it; a question before each action that locks out or cannot be undone (FR-056).
- [ ] T033 [US2] End-to-end tests of invites and of managing a user in `web/e2e/accounts.spec.ts` and `shell.spec.ts`; the pages in the accessibility and width checks

**Checkpoint**: Administrators run an instance with several people.

---

## Phase 5: User Story 3 - A user manages their own account (Priority: P1)

**Goal**: Name, password, sessions, data export, account deletion

**Independent Test**: With two browsers signed in as one user, change the password, look at the sessions, export, delete

- [ ] T034 [US3] Changing the password, listing and ending sessions, and reconfirmation in `internal/auth/account.go`
  - A wrong current password counts as a failed sign-in; a recent sign-in is one within 5 minutes by `sessions.authenticated_at` of data-model.md (FR-012 to FR-014).
- [ ] T035 [US3] Deletion of one's own account in `internal/accounts/delete.go`
  - FR-052, FR-041; a test runs it against each other change of the account.
- [ ] T036 [US3] Archive of a user's data in `internal/export/export.go` and `docs/DATA-EXPORT.md`
  - Manifest, account, sessions, settings and security events from one snapshot (FR-051); identities and passkeys follow with their stories.
- [ ] T037 [US3] Operations of one's own account and settings in `internal/httpapi/me.go` and `settings.go`
  - `updateMe`, `changePassword`, `listMySessions`, `endAllMySessions`, `listMySettings`, `putMySetting`, `deleteMySetting`, `exportMyData`, `deleteMyAccount`.
- [ ] T038 [US3] Account page `web/src/pages/settings/Account.vue` with `web/src/components/AccountExport.vue`, `AccountDeletion.vue` and `web/src/api/downloads.ts`
- [ ] T039 [US3] Sessions page `web/src/pages/settings/Sessions.vue` and signing in again for a sensitive change in `web/src/components/SignInAgain.vue`, `RecentSignInHint.vue` and `web/src/composables/useSignInAgain.ts`
  - A user who could not sign in again is told so and not led into a sign-out.
- [ ] T040 [US3] End-to-end tests of the account, sessions, export and deletion in `web/e2e/accounts.spec.ts` and `shell.spec.ts`

**Checkpoint**: The P1 stories are complete: the usable minimum.

---

## Phase 6: User Story 4 - A user protects the password with an authenticator app (Priority: P2)

**Goal**: A code of an app or a recovery code after the password

**Independent Test**: Set up an app, sign in with a code, sign in with a recovery code, remove the app

- [ ] T041 [US4] Authenticator app and recovery codes in `internal/auth/authenticator.go` and `recovery.go` with `internal/store/queries/account_security.sql`
  - FR-017, FR-019; `authenticators.confirmed_at`, `authenticators.last_step`, `recovery_codes.code_hash` and `recovery_codes.used_at` of data-model.md; the key is the internal setting `auth.authenticator_key`.
- [ ] T042 [US4] Code step of a password sign-in in `internal/auth/codestep.go`, also after a reset link in `internal/accounts/reset.go`
  - FR-018, FR-021; `started_sign_ins.token_hash` and `started_sign_ins.expires_at` of data-model.md; bound to the browser by a cookie.
- [ ] T043 [US4] Removal for somebody else in `internal/accounts/admin.go` and command `tonesmith admin remove-authenticator` in `cmd/tonesmith/admin.go`
  - Ends the sessions; not for the administrator's own account (FR-020).
- [ ] T044 [US4] Operations `finishSignInWithCode`, `getMySecurity`, `startAuthenticator`, `confirmAuthenticator`, `removeAuthenticator`, `renewRecoveryCodes` and `adminRemoveAuthenticator` in `internal/httpapi/auth.go`, `me.go` and `admin_users.go`; the archive says whether an app is set up
- [ ] T045 [US4] Code step `web/src/components/CodeStep.vue` on the sign-in and link pages, Security page `web/src/pages/settings/Security.vue` with `web/src/components/security/AuthenticatorSection.vue` and `RecoveryCodes.vue`, removal in `web/src/components/admin/UserDialog.vue`
- [ ] T046 [US4] End-to-end tests of the authenticator app in `web/e2e/security.spec.ts`; "Authenticator app" and "A lost phone" in `docs/AUTHENTICATION.md`

**Checkpoint**: A known password alone no longer opens a protected account.

---

## Phase 7: User Story 5 - A user signs in with a passkey (Priority: P2)

**Goal**: Passkeys, and accounts without a password

**Independent Test**: Add a passkey, sign out, sign in with it, remove the password, sign in with the passkey again

- [ ] T047 [US5] The rule on usable ways to sign in in `internal/auth/methods.go` and removing the password in `internal/auth/removepassword.go`
  - FR-024, FR-025; data-model.md "Ways to sign in".
- [ ] T048 [US5] Adding, listing, renaming and removing passkeys in `internal/passkey/passkeys.go` with `internal/store/queries/passkeys.sql`
  - FR-022; `passkeys.credential_id`, `passkeys.name`, `passkey_ceremonies.intent`, `passkey_ceremonies.session_id` and `passkey_ceremonies.expires_at` of data-model.md; unavailable without a host name.
- [ ] T049 [US5] Signing in with a passkey in `internal/passkey/signin.go`
  - FR-023; `passkey_ceremonies.source` of data-model.md limits the open ceremonies of a client.
- [ ] T050 [US5] Operations of passkeys and `removePassword` in `internal/httpapi/passkeys.go` and `me.go`; `passkeys.json` in `internal/export/export.go`
- [ ] T051 [US5] Passkeys in the web app: `web/src/api/passkeys.ts`, the button of `web/src/pages/SignIn.vue`, `web/src/components/security/PasskeysSection.vue` and `PasswordRemoval.vue`, and the remaining passkeys after a reset in `web/src/pages/LinkComplete.vue`
- [ ] T052 [US5] End-to-end tests with the browser's virtual authenticator in `web/e2e/security.spec.ts`; "Passkeys and removing the password" in `docs/AUTHENTICATION.md`

**Checkpoint**: An account can live without a password.

---

## Phase 8: User Story 6 - People sign in through an identity provider (Priority: P2)

**Goal**: Providers, linked identities, joining through a provider, the password sign-in switch

**Independent Test**: With a test provider: add it, link, sign in, join by invite, turn password sign-in off and on

- [ ] T053 [US6] Test provider in `internal/testutil/fakeoidc/fakeoidc.go`, which signs its tokens and can misbehave; the exception in `docs/DEVELOPMENT.md` and `.claude/rules/tests.md`
- [ ] T054 [US6] Discovery, code exchange and token check in `internal/oidc/discovery.go` and `verifier.go`
  - research.md "OpenID Connect": time limits, bounded retries, no redirect at the token endpoint, asymmetric signatures only.
- [ ] T055 [US6] Providers in `internal/oidc/providers.go` with `internal/store/queries/oidc.sql`
  - FR-026, FR-030; `identity_providers.slug`, `identity_providers.display_name`, `identity_providers.issuer` and `identity_providers.scopes` of data-model.md; the client secret is a secret setting that only this package changes.
- [ ] T056 [US6] Sign-in, linking and joining in `internal/oidc/flows.go` and `identities.go`
  - FR-027 to FR-029, FR-032; `oidc_flows.intent`, `oidc_flows.session_id`, `oidc_flows.link_id`, `oidc_flows.expires_at`, `oidc_flows.source`, `external_identities.issuer`, `external_identities.subject` and `external_identities.user_id` of data-model.md.
- [ ] T057 [US6] Password sign-in switch in `internal/oidc/passwordsignin.go`, its effect in `internal/auth` and `internal/accounts`, and command `tonesmith admin enable-password-sign-in` in `cmd/tonesmith/admin.go`
  - FR-033 to FR-035, SC-005: a guard of the setting `auth.password_sign_in`; while off, no path accepts or sets a password.
- [ ] T058 [US6] Browser steps and operations of providers and identities in `internal/httpapi/oidc.go`
  - `startOidc`, `oidcCallback`, `listSignInProviders`, `listMyIdentities`, `unlinkIdentity`, the operations on identity providers; linking only from the instance's own page; failures lead to the sign-in page and are logged at a bounded rate (FR-031).
- [ ] T059 [US6] Operations on instance settings and the switch in `internal/httpapi/settings.go`; `identities.json` in `internal/export/export.go`
- [ ] T060 [US6] Linked sign-in in the web app: `web/src/components/ProviderLinks.vue`, `web/src/composables/useSignInProviders.ts`, `web/src/api/oidcFailures.ts`, `web/src/pages/settings/Identities.vue`, and the sign-in and link pages
- [ ] T061 [US6] Administrator pages `web/src/pages/admin/IdentityProviders.vue` and `InstanceSettings.vue` with `web/src/components/admin/ProviderDialog.vue` and `PasswordSignIn.vue`
- [ ] T062 [US6] End-to-end tests of linking, the switch and signing in with a passkey while it is off in `web/e2e/shell.spec.ts` and `security.spec.ts`; "Linked sign-in" in `docs/AUTHENTICATION.md`, "Nobody can sign in" in `docs/TROUBLESHOOTING.md`

**Checkpoint**: An instance can run without passwords.

---

## Phase 9: User Story 7 - Administrators see what happened (Priority: P2)

**Goal**: The security events, page by page

**Independent Test**: Do one of each recorded action and find it in the list with its time, actor and address

- [ ] T063 [US7] Reading the events in `internal/securitylog/query.go` and operation `adminListSecurityEvents` in `internal/httpapi/admin_security.go`
  - FR-042, FR-044; newest first with a cursor; a test makes each kind of `security_events.kind` of data-model.md through the API or the command line.
- [ ] T064 [US7] Security events page `web/src/pages/admin/SecurityEvents.vue`, its end-to-end check in `web/e2e/shell.spec.ts`, and "Security events" in `docs/AUTHENTICATION.md`

**Checkpoint**: The P2 stories are complete.

---

## Phase 10: User Story 8 - An external login stands in front of the instance (Priority: P3)

**Goal**: Cloudflare Access in place of the built-in login

**Independent Test**: With made-up signed tokens: first visit, unknown person, bad token, disabled account

- [ ] T065 [US8] The `EXTERNAL_AUTH*` settings in `internal/config/config.go` and `validate.go` (FR-036)
- [ ] T066 [US8] Test team in `internal/testutil/fakeaccess/fakeaccess.go` and the token check in `internal/cfaccess/verifier.go` and `keys.go`
  - research.md "Cloudflare Access"; without a key everybody is refused.
- [ ] T067 [US8] Account of a listed person in `internal/accounts/external.go`
  - Created on the first visit; one sign-in event per token.
- [ ] T068 [US8] The check in front of every request in `internal/httpapi/external.go`, wired in `internal/app/app.go`
  - FR-037, FR-038: pages and files too, only the health probes not; the operations of the built-in login are refused; deletion needs the typed confirmation only.
- [ ] T069 [US8] The web app under the external login: `web/src/api/access.ts`, `web/src/components/AccessNotice.vue`, `web/src/router.ts`, `web/src/components/TopBar.vue`; "Cloudflare Access as the login" in `docs/AUTHENTICATION.md`, "Cloudflare Tunnel" in `docs/DEPLOYMENT.md`

**Checkpoint**: A private instance needs no login of its own.

---

## Phase 11: User Story 9 - The operator keeps and rotates the encryption keys (Priority: P3)

**Goal**: A new key without entering a secret again

**Independent Test**: Store secrets, add a new first key, restart, wait, remove the old key, restart, use the secrets

- [ ] T070 [US9] Job `reencrypt_secrets` in `internal/jobs/reencrypt.go`, queued by a start that needs it in `internal/app/app.go`
  - FR-050, SC-008; `settings.ciphertext` and `settings.key_id` of data-model.md; in batches, a change made meanwhile wins, instances with another first key leave the job alone, the end is logged with what remains.
- [ ] T071 [US9] `docs/ENCRYPTION-KEYS.md`: format, checks at start, rotation with one and several instances, a lost key

**Checkpoint**: All stories are complete.

---

## Phase 12: Polish & Cross-Cutting Concerns

- [ ] T072 [P] Focus after actions, also refused ones, in `web/e2e/focus.spec.ts`, and all pages in every theme and width in `web/e2e/shell.spec.ts` (FR-055, SC-009)
- [ ] T073 [P] Documents: `README.md`, `docs/README.md`, `ARCHITECTURE.md`, `SECURITY.md`, `API.md`, `OBSERVABILITY.md`, `DESIGN.md` and `TROUBLESHOOTING.md` complete and true, the accounts item leaves `docs/ROADMAP.md`, `scripts/test-docs.sh` knows the new documents (FR-059, SC-010)
- [ ] T074 Replace `specs/001-accounts/contracts/openapi.yaml` by a pointer to `api/openapi.yaml` in `specs/001-accounts/contracts/README.md`, after comparing the two
- [ ] T075 Run the walk-through of `specs/001-accounts/quickstart.md`, `task check`, `task test:e2e` and the image smoke test, and fix what they show (SC-001 to SC-003)

---

## Dependencies & Execution Order

- Phase 1 → Phase 2 → everything else.
- US1 → US2 → US3: US2 needs accounts and sign-in; US3 needs the settings frame of US2.
- US4 needs US3 (recent sign-in). US5 needs US4: removing a password removes the app. US6 needs US5: a passkey counts as a
  way to sign in. US7 needs US6 for all kinds of events.
- US8 needs US1 to US3, and US5 and US6 to refuse their operations. US9 needs Phase 2 and one stored secret (US4 or US6).
- Polish comes last.

### Parallel Opportunities

- T002 and T003 beside T001; T015 beside T016; T072 beside T073.
- US9 beside US7 or US8, once US6 is done.
- Within a story, server and web tasks follow each other, because the web app is typed by the generated API.

## Parallel Example: User Story 1

```text
T015 Password rules and hashing in internal/auth/password.go
T016 Sessions and their cookie in internal/auth/sessions.go and cookie.go
```

## Implementation Strategy

- **MVP**: Phases 1 to 3: one administrator with an account. Useful to others after Phase 5.
- **Then** one story after the other, each phase one commit that is green by itself.
- The full gate runs once, in T075; every task runs the focused tests of what it changed.

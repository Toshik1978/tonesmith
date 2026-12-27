# Feature Specification: Accounts

**Feature Branch**: `001-accounts`

**Created**: 2026-12-26

**Status**: Draft

**Input**: User description: "People sign in to a self-hosted ToneSmith instance and protect their account, and
administrators manage who may use it: invite-only accounts with a password, an authenticator app, passkeys and identity
providers, or an external login in front of the instance; settings with encrypted secrets, security events, data export
and account deletion."

## User Scenarios & Testing *(mandatory)*

Roles: the **operator** runs the instance and has its configuration and command line. An **administrator** is a user
whose email address the configuration names. A **user** is anybody with an account, administrators included. An
**invitee** holds an invite and has no account yet.

### User Story 1 - The first administrator gets in (Priority: P1)

The operator installs an instance, names an administrator in the configuration and prints a setup link on the command
line. The administrator opens it, chooses a name and a password, and is signed in. Later they sign in with email and
password.

**Why this priority**: Nothing else can be used, and no record can belong to anybody, before one person has an account.

**Independent Test**: On an empty instance, print the link, complete it, sign out and sign in again.

**Acceptance Scenarios**:

1. **Given** an empty instance with a configured administrator, **When** the operator asks for a setup link for that
   address, **Then** the command prints one link and nothing else, and the link opens a page that asks for a name and a
   password.
2. **Given** an open setup link, **When** the administrator completes it with an acceptable password, **Then** the
   account exists, they are signed in as an administrator, and the link no longer works.
3. **Given** an address that the configuration does not name as an administrator, **When** the operator asks for a setup
   link for it, **Then** the command refuses and no link exists.
4. **Given** an account, **When** its user signs in with the right email and password, **Then** they reach the start page
   or the page they had asked for.
5. **Given** a wrong password, an unknown address or a disabled account, **When** somebody signs in, **Then** all three
   get the same answer.
6. **Given** nobody is signed in, **When** a page or an operation for users is requested, **Then** it is refused and the
   web app shows the sign-in page.

---

### User Story 2 - Administrators decide who has an account (Priority: P1)

An administrator invites a person with a one-time link, gives a new link to somebody who lost their password, ends
sessions, and disables, enables or deletes accounts.

**Why this priority**: The instance is invite-only and for several people; without this, only administrators could use it.

**Independent Test**: Invite a person, let them join, reset their password, disable, enable and delete them.

**Acceptance Scenarios**:

1. **Given** an administrator, **When** they invite an address without an account, **Then** they see the link once, and
   the invite is listed as pending until it is used, revoked or expired.
2. **Given** an open invite, **When** the invitee completes it, **Then** an ordinary user's account for the invited
   address exists and they are signed in.
3. **Given** a user who lost their password, **When** the administrator issues a reset link and the user completes it,
   **Then** the new password works, the old one does not, and every earlier session of the user has ended.
4. **Given** a signed-in user, **When** an administrator disables their account, **Then** their next request is refused
   and they cannot sign in until the account is enabled.
5. **Given** a user who is no administrator, **When** they request any administrator page or operation, **Then** it is
   refused.
6. **Given** the only administrator with an active account, **When** their account would be deleted or disabled,
   **Then** it is refused.

---

### User Story 3 - A user manages their own account (Priority: P1)

A user changes their name and password, sees where they are signed in, signs out here or everywhere, downloads their
data and deletes their account.

**Why this priority**: Control over one's sessions, data and account is owed to every user from the first day.

**Independent Test**: With two browsers signed in as one user, change the password, look at the sessions, export, delete.

**Acceptance Scenarios**:

1. **Given** a user signed in on two devices, **When** they change their password on one, **Then** that one stays signed
   in and the other is signed out.
2. **Given** a user signed in on two devices, **When** they choose to sign out everywhere, **Then** both are signed out.
3. **Given** a signed-in user, **When** they download their data, **Then** they get one archive in a documented, open
   format with everything the accounts feature stores about them and with no secret in it.
4. **Given** a signed-in user, **When** they confirm the deletion of their account, **Then** the account and all their
   data are gone and they are signed out.

---

### User Story 4 - A user protects the password with an authenticator app (Priority: P2)

A user connects an authenticator app and keeps recovery codes. From then on the password alone does not sign them in.

**Why this priority**: It closes the most common way into an account, a password that somebody else knows.

**Independent Test**: Set up an app, sign in with a code, sign in with a recovery code, remove the app.

**Acceptance Scenarios**:

1. **Given** a user with a password and a recent sign-in, **When** they scan the shown key and enter a right code,
   **Then** the protection is on, ten recovery codes are shown once, and their other sessions end.
2. **Given** a protected account, **When** the right password is given, **Then** nobody is signed in until a code of the
   app or an unused recovery code is given too.
3. **Given** a code that was used, **When** it is given again, **Then** it is refused.
4. **Given** a user who lost the phone and the codes, **When** an administrator removes the authenticator, **Then** the
   user's sessions end and the password alone signs them in.
5. **Given** a protected account, **When** its password is reset by a link, **Then** a code is still asked for.

---

### User Story 5 - A user signs in with a passkey (Priority: P2)

A user adds a passkey and signs in with the fingerprint, face or PIN of a device, without typing an address or a
password. They may then remove the password.

**Why this priority**: It is the safest and the quickest way to sign in, but the instance is usable without it.

**Independent Test**: Add a passkey, sign out, sign in with it, remove the password, sign in with the passkey again.

**Acceptance Scenarios**:

1. **Given** a recent sign-in, **When** the user names and confirms a new passkey, **Then** it is listed with its name
   and dates, and signs them in from the sign-in page.
2. **Given** an account with an authenticator app, **When** the user signs in with a passkey, **Then** no code is asked.
3. **Given** a passkey or a usable linked identity, **When** the user removes the password, **Then** the authenticator
   app and recovery codes go with it and the other sessions end.
4. **Given** a passkey that is the only way to sign in, **When** the user removes it, **Then** it is refused.
5. **Given** an instance or a browser that cannot use passkeys, **When** the user opens the security page, **Then** it
   says so and offers no button.

---

### User Story 6 - People sign in through an identity provider (Priority: P2)

An administrator connects an OpenID Connect provider. Users link their identity there and sign in with it; invitees may
join with it instead of choosing a password. An administrator may then turn password sign-in off.

**Why this priority**: Many self-hosters run a provider already; those who do not lose nothing.

**Independent Test**: With a test provider: add it, link, sign in, join by invite, turn password sign-in off and on.

**Acceptance Scenarios**:

1. **Given** a provider that was added and enabled, **When** a user with a recent sign-in links their identity, **Then**
   the sign-in page's button for the provider signs them in.
2. **Given** an identity that is linked to no account, **When** somebody signs in with it, **Then** it is refused, also
   when its email address belongs to an account, and no account is created.
3. **Given** an open invite, **When** the invitee joins through a provider, **Then** the account exists with that
   identity linked and without a password.
4. **Given** no enabled provider, or an acting administrator without a linked identity or a passkey, **When** they turn
   password sign-in off, **Then** it is refused with the reason.
5. **Given** users with no other way in, **When** an administrator is about to turn password sign-in off, **Then** they
   are told how many before they confirm.
6. **Given** password sign-in is off and the provider is broken, **When** the operator turns it on from the command
   line, **Then** the passwords people had work again.
7. **Given** a provider that is the only way in for some user, **When** an administrator disables or deletes it, **Then**
   it is refused.

---

### User Story 7 - Administrators see what happened (Priority: P2)

An administrator looks through the security events: who signed in, failed to, changed what about which account.

**Why this priority**: Self-hosters must be able to trace misuse, but daily use does not depend on it.

**Independent Test**: Do one of each recorded action and find it in the list with its time, actor and address.

**Acceptance Scenarios**:

1. **Given** actions of users and administrators, **When** an administrator opens the events, **Then** they see them
   newest first, with time, actor, person concerned and client address, and can go on to older ones.
2. **Given** an event older than 180 days, **When** the cleanup has run, **Then** the event is gone.

---

### User Story 8 - An external login stands in front of the instance (Priority: P3)

The operator runs a private instance behind Cloudflare Access. People sign in there and are in ToneSmith at once.

**Why this priority**: It serves small private instances; all others use the built-in login.

**Independent Test**: With made-up signed tokens: first visit, unknown person, bad token, disabled account.

**Acceptance Scenarios**:

1. **Given** the external login is configured, **When** a listed person arrives with a valid token, **Then** they are in,
   and their account is created on the first visit.
2. **Given** a request without a valid token, **When** it reaches the instance in any way, **Then** it is refused, pages
   and files included.
3. **Given** a person who is not listed or whose account is disabled, **When** they arrive with a valid token, **Then**
   they see a page that says they have no access.
4. **Given** the external login, **When** a user looks at the app, **Then** nothing of the built-in login is offered, and
   its operations are refused.
5. **Given** the operator goes back to the built-in login, **When** the instance starts, **Then** the accounts and data
   are as before, and a reset link from the command line gives a password to an account without one.

---

### User Story 9 - The operator keeps and rotates the encryption keys (Priority: P3)

The operator supplies the key that protects stored secrets and can replace it without losing any.

**Why this priority**: Rotation is rare, but it must be possible without entering every secret again.

**Independent Test**: Store secrets, add a new first key, restart, wait, remove the old key, restart, use the secrets.

**Acceptance Scenarios**:

1. **Given** stored secrets, **When** the operator puts a new key first and restarts, **Then** the secrets keep working
   and move to the new key in the background, after which the old one can be removed.
2. **Given** a key that is wrong, or missing while secrets need it, **When** the instance starts, **Then** it stops
   before serving anything and names the key by its ID only.

### Edge Cases

- A link that is used, expired, revoked or made up gives the same answer every time.
- A second link for the same purpose and person ends the first.
- Two people complete the same link, or two requests use the same code, at the same moment: exactly one succeeds.
- An account is deleted while another request of its user is under way: nothing of the deleted user remains or returns.
- Another user signs in in the same browser while an old page is still open: the old page changes nothing.
- A session ends while a page is open: the page says so and leads to the sign-in and back.
- Many people sign in at the same moment: some are told that the instance is busy, and it does not count as a failure.
- A user who could not sign in again (no usable way in) is told so before signing out everywhere, and is not led into a
  sign-out where a recent sign-in is needed.
- The clock of the phone is slightly wrong: the code of the neighbouring half-minute is accepted.
- An identity provider is down or misconfigured: only signing in through it fails.
- The host name of the instance changes: passkeys made for the old one stop working, and the documents say so.
- The token of the external login expires while a page is open: the page says so and goes on after a new sign-in.

## Requirements *(mandatory)*

### Functional Requirements

**Accounts and links**

- **FR-001**: There MUST be no open sign-up. An account is created only from a setup link, an invite, or the first visit
  of a listed person under the external login.
- **FR-002**: The configuration alone MUST name the administrators, by email address. There are two roles:
  administrator and user.
- **FR-003**: The operator MUST be able to issue, on the command line, a setup link for a configured administrator who
  has no account, and a reset link for an existing account.
- **FR-004**: Administrators MUST be able to issue and revoke invites and reset links and to see the pending ones.
- **FR-005**: A link MUST work once, be shown once, when it is issued, and expire: a setup link after 24 hours, an invite
  and a reset link after a configurable time (by default 7 days and 24 hours). A new link for the same purpose and
  person MUST end the earlier one. The instance sends no email.
- **FR-006**: Email addresses MUST be unique without regard to case.

**Password and sessions**

- **FR-007**: A password MUST have 12 to 256 characters and MUST NOT be among the most common ones. There are no other
  rules about its characters.
- **FR-008**: A failed sign-in MUST NOT tell whether the address exists, the password was wrong or the account is
  disabled.
- **FR-009**: After 5 failures for an account or 50 from one client address within 15 minutes, further attempts MUST be
  refused unchecked for a minute, doubling with each failure up to 15 minutes. The network of a home connection counts
  as one address. The current password asked for elsewhere counts too. A browser in which the account was signed in
  before MUST be counted apart from the account, so that failures elsewhere do not refuse it.
- **FR-010**: The number of passwords checked at once MUST be bounded by the configuration; who gets no turn is told to
  try again, and that is no failure.
- **FR-011**: A session MUST end after a configurable time without use (by default 14 days) and a configurable time after
  sign-in (by default 30 days), at sign-out, and when the account is disabled or deleted.
- **FR-012**: Users MUST be able to see their sessions with device, address and times, to sign out, and to sign out
  everywhere.
- **FR-013**: Users MUST be able to change their name and to set or change their password. A change ends their other
  sessions; a reset ends all earlier ones, and afterwards shows the passkeys and linked identities that remain.
- **FR-014**: Setting up, removing or renewing anything that signs a user in (authenticator app, recovery codes,
  passkeys, linked identities, removal of the password) MUST need a sign-in within the last 5 minutes. When it is older,
  the page MUST offer to sign in again and return. The same holds for what an administrator does that could give
  somebody a lasting way in: invites, reset links, enabling an account, removing an authenticator app, adding or changing
  a provider, and the switch of password sign-in. Removing or renewing any of these MUST end the user's other sessions,
  and disabling or deleting a provider the sessions of the users linked through it, except the acting administrator's.
- **FR-015**: A change sent from a page that was loaded for one user MUST be refused when another user is signed in in
  the same browser by then.
- **FR-016**: Changes MUST be accepted only from the instance's own pages or from a client that is no browser, and
  requests only for the configured address of the instance.

**Authenticator app**

- **FR-017**: A user with a password MUST be able to set up one authenticator app, which takes effect only after a right
  code. Its key is not shown again.
- **FR-018**: With an app set up, the right password MUST start a second step of 10 minutes, bound to the browser, that
  only a code of the app or a recovery code finishes. A code works once; codes of the neighbouring half-minutes are
  accepted; a wrong one counts as a failed sign-in.
- **FR-019**: Setting up MUST give ten recovery codes, shown once, each usable once. The user sees how many are left and
  can make ten new ones, which replace the earlier.
- **FR-020**: An administrator, for another user, and the operator, on the command line, MUST be able to remove an
  authenticator app. That ends the user's sessions.
- **FR-021**: Signing in with a passkey or through a provider MUST ask for no code. A password reset MUST keep the app.

**Passkeys**

- **FR-022**: Users MUST be able to add up to 20 passkeys, each with a name, see when each was added and last used, and
  rename and remove them.
- **FR-023**: Signing in with a passkey MUST need no email address, MUST require that the device verifies the person, and
  MUST work while password sign-in is off. Every failure gets the same answer.
- **FR-024**: A user MUST be able to remove their password while another usable way in remains.
- **FR-025**: The last usable way of a user to sign in MUST NOT be removable, whatever it is.

**Identity providers**

- **FR-026**: Administrators MUST be able to add, change, enable, disable and delete OpenID Connect providers. The issuer
  of a provider cannot change. The page shows the address to register at the provider.
- **FR-027**: Users MUST be able to link one identity per provider and to unlink it. An identity belongs to one account
  and is recognized by issuer and subject only, never by email address.
- **FR-028**: Invitees MUST be able to join through an enabled provider, only in the browser that opened the invite.
- **FR-029**: Linking MUST start only from the instance's own page. A sign-in through a provider in a browser that is
  signed in already MUST change nothing.
- **FR-030**: A provider MUST NOT be disabled or deleted while it is the only usable way in for a user with an active
  account. Disabled accounts do not count. A disabled provider MUST NOT be deleted while an active user linked through
  it has no other way in.
- **FR-031**: A failing provider MUST affect only the sign-in through it. The user gets a message, the operator a log
  entry that names the provider and the kind of failure, and nothing of the provider's answer.
- **FR-032**: The number of provider sign-ins in progress MUST be limited per client address (100).
- **FR-033**: An administrator MUST be able to turn password sign-in off and on. Turning it off needs an enabled provider
  and an acting administrator who can sign in without a password, and tells beforehand how many users cannot.
- **FR-034**: While password sign-in is off, passwords MUST be neither accepted nor offered anywhere, and MUST be kept.
  A password then counts as no way in.
- **FR-035**: The operator MUST be able to turn password sign-in on from the command line.

**External login**

- **FR-036**: The operator MUST be able to configure Cloudflare Access as the login, with the team, the audience and the
  list of people. An incomplete configuration, or an administrator who is not in the list, MUST stop the start.
- **FR-037**: Every request except the health probes MUST then carry a valid signed token of that team and audience for a
  person in the list whose account is not disabled. Nothing else in the request counts as identity.
- **FR-038**: Under the external login the built-in login, its links, sessions, factors and providers MUST be neither
  offered nor served. Going back MUST leave accounts and data as they were.

**Administration and records**

- **FR-039**: Administrators MUST see all users with name, address, role, status, dates and ways to sign in, and MUST be
  able to end a user's sessions and to disable, enable and delete another user.
- **FR-040**: Administrators MUST NOT see or change the content, settings, secrets, sessions' tokens or identities'
  subjects of a user, and MUST NOT be able to act as one.
- **FR-041**: The last administrator with an active account MUST NOT be deletable or disablable.
- **FR-042**: Sign-ins (successful, and failed ones within bounds), sign-outs, links, and every change to an account, a
  provider or an instance setting MUST be recorded as a security event with time, actor, person concerned and client
  address, together with the change itself. The operator's commands are recorded without an actor. The new name of a
  passkey is only a label for its owner and is not recorded.
- **FR-043**: What anybody can repeat without an account MUST be recorded in bounded number, not one by one.
- **FR-044**: Only administrators MUST be able to read the events, page by page. They are kept for 180 days.

**Settings and secrets**

- **FR-045**: There MUST be one mechanism for settings of the instance, which administrators change, and of a user, which
  that user changes. A feature declares each setting with its scope, type (text, yes/no, whole number, choice, secret),
  limits and default. A value that does not fit is refused with the reason; an undeclared one does not exist.
- **FR-046**: Several instance settings MUST be changeable together, all or none. Removing a value restores the default.
- **FR-047**: A secret MUST be stored encrypted, bound to its setting, and MUST NOT be shown again: only whether it is
  set and since when. A setting that belongs to the service itself appears in no list.
- **FR-048**: Accounts declare the password sign-in switch, the client secret of each provider and the key of each
  authenticator app. The web app shows the switch; it has no general settings form yet.
- **FR-049**: The operator MUST supply the encryption keys, each with an ID; the first encrypts, the others only read. A
  wrong key, or a missing one that secrets need, MUST stop the start before anything is served.
- **FR-050**: Secrets under an older key MUST be moved to the first one in the background, without a user noticing and
  without losing a change made at the same time.

**Data of the user**

- **FR-051**: Users MUST be able to download an archive of everything this feature stores about them: account, sessions,
  identities, passkeys, settings and security events, in a documented, versioned, open format. Secrets are named as set,
  never included; the address of an administrator who acted on the account is left out.
- **FR-052**: Users MUST be able to delete their account after typing a confirmation and giving the password, or, when
  they have none or password sign-in is off, after a recent sign-in. Under the external login the confirmation alone is
  enough. Everything that belongs to them goes; security events stay for their 180 days and name the deleted account by
  its ID only.
- **FR-053**: Expired sessions, links, started sign-ins, counters and events MUST be removed regularly without anybody
  acting.

**Web app**

- **FR-054**: There MUST be pages for signing in, completing a link, the user's account, security, sessions and linked
  identities, and for administrators users, identity providers, instance settings and security events. A menu on every
  page shows whose account it is.
- **FR-055**: Each page MUST work with the keyboard alone, with a screen reader, from 360 px width, in the light and the
  dark theme, and MUST follow the design guide.
- **FR-056**: A question MUST come before every action that cannot be undone or that locks somebody out, and MUST say what
  will happen.

**For the operator**

- **FR-057**: Neither passwords, codes, tokens, links nor secrets may appear in logs, error messages, metrics or
  addresses that a server sees. Email addresses and names may not appear in logs or metrics.
- **FR-058**: The operator MUST be able to see from the metrics how many sign-ins succeeded, failed, were throttled or
  found the instance busy, per method, and how the background jobs do.
- **FR-059**: The documents MUST say how to install the first administrator, configure each part, rotate keys, recover
  from every lockout, and what the archive holds.

### Key Entities

- **User**: a person with an account: email address, name, status (active or disabled), dates. Owns everything below that
  is marked as theirs.
- **Password**, **authenticator app**, **recovery codes**, **passkey**, **linked identity**: the user's ways to sign in
  and what protects them.
- **Session**: one signed-in browser of a user, with device, address, start and last use.
- **One-time link**: a setup, invite or reset link: purpose, person, issuer, expiry, and whether it was used or revoked.
- **Started sign-in**: a password sign-in that waits for a code, or a sign-in in progress at a provider.
- **Identity provider**: name, issuer, client, whether enabled; its secret is a setting.
- **Setting**: a declared value of the instance or of a user.
- **Security event**: what happened, when, by whom, to whom, from where.
- **Encryption key**: supplied by the operator; the instance remembers only its ID and a check value.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: An operator with a running instance has the first administrator signed in within 5 minutes, using the
  documents only.
- **SC-002**: An invited person has an account within 2 minutes of opening the link.
- **SC-003**: Signing in takes a user at most 10 seconds with a password and at most 5 with a passkey, from opening the
  page, on an ordinary connection.
- **SC-004**: For every operation on a user's data, a test shows that another user, and an administrator, can neither read
  nor change it.
- **SC-005**: No sequence of actions in the web app leaves an instance without an active administrator account, or lets a
  user remove their own last way in; whatever else locks an administrator out, one command of the operator undoes.
- **SC-006**: Somebody who guesses passwords gets no more than 20 tries at one account in the first hour, and about as
  many in every later one.
- **SC-007**: No secret used in the automated tests turns up in a log, a metric or an answer that is not meant to show it.
- **SC-008**: A key rotation needs two restarts and no secret entered again.
- **SC-009**: Every page passes the automated accessibility check at 360 px and on a wide screen, in both themes.
- **SC-010**: From each documented lockout (lost password, phone, codes, provider, or key) there is a way back that takes
  the operator or an administrator less than 5 minutes; a lost key costs only the secrets stored under it.

## Assumptions

- The instance is reached over HTTPS at one address; passkeys need a host name there, not an IP address.
- Links are passed on by people over a channel they trust; whether an email address belongs to a person is not checked.
- An authenticator app and passkeys are each user's choice; an administrator cannot demand them.
- Settings pages for further settings, open registration, email, more roles and further tuning of the look of these pages
  are out of scope. So is everything about tabs, books, tracks, rigs and notes; each adds its own part to the settings and
  to the export when it is built.
- Two or more instances may share one database; the limits, sessions and background work hold across them.

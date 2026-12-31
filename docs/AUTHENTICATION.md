# Authentication

How people sign in to a ToneSmith instance, also to one that has no login of its own, because
[Cloudflare Access](#cloudflare-access-as-the-login) stands in front of it.

## Accounts

A user signs in with their email address and password, with a passkey
([Passkeys and removing the password](#passkeys-and-removing-the-password)), or through an identity provider that they
have linked to their account ([Linked sign-in](#linked-sign-in)).

There is no open sign-up. The administrators are those whom `ADMIN_EMAILS` names: the operator prints a setup link for
one of them on the command line, and its holder chooses a display name and a password
([The first administrator](DEPLOYMENT.md#the-first-administrator)). A setup link works once, for 24 hours.

Everybody else needs an invite from an administrator, which works once, for `INVITE_TTL`
([Settings](CONFIGURATION.md#settings)); its holder chooses a display name and a password
([Managing accounts](#managing-accounts)).

A password has 12 to 256 characters and is not one of the most common ones. There are no other rules about its
characters.

A forgotten password is replaced through a reset link, which an administrator issues, or the operator on the command
line ([A forgotten password](DEPLOYMENT.md#a-forgotten-password)). Its holder chooses a new password, which ends every
session of the account and signs them in; an account with an authenticator app is asked for a code first
([Authenticator app](#authenticator-app)). Passkeys stay, and the page of the link lists them after the reset, so that the
holder sees what else signs in.

## Managing accounts

An administrator does this in the web app, under **Settings**, **Users**, in the account menu; to anybody else the pages
and their operations are refused. The instance sends no email: every link is shown once, to be copied and passed on over
a channel you trust. The same operations are in the [API](API.md) under `/api/v1/admin`.

- **Invite someone.** Enter their address under **Invite someone** and choose **Create invite**. The invite is listed
  under **Pending invites** until it is used, revoked or expired. A new invite for the same address ends the earlier one,
  and **Revoke invite** ends it without another.
- **Give a new password.** **Manage** on the account, then **Issue reset link**. The link works once, for
  `RESET_LINK_TTL` ([Settings](CONFIGURATION.md#settings)), and ends the one issued before. While it is open the dialog
  says until when, and offers **Revoke reset link**. While [password sign-in is off](#password-sign-in-turned-off) none
  is issued, and the dialog says so.
- **Sign somebody out everywhere.** **End sessions**. It also ends the unused invites and reset links that they issued.
  They may sign in again.
- **Keep somebody out for a time.** **Disable** signs them out everywhere, ends their open reset link and the
  invites and reset links they issued, and refuses their sign-in until **Enable**.
- **Remove somebody.** **Delete account** removes the account and everything it owns, for good.

**Manage** also says how the account can sign in: with a password, a passkey, an identity provider or several of them.
An administrator cannot see or remove the passkeys or the linked identities of somebody else; **Disable** keeps them out
as it keeps the password out.

An administrator is shown the data of an account, not what the user owns, but can get at that too:
[What an administrator can reach](SECURITY.md#what-an-administrator-can-reach) says how. They cannot disable or delete
their own account there, or issue themselves a reset link: they change their password under **Account**. The last
administrator with an active account stays. They can also remove the authenticator app of a user who has lost it
([Authenticator app](#authenticator-app)).

## Your own account

A signed-in user looks after their own account under **Settings**, in the account menu: under **Account**, **Security**,
**Linked identities** and **Sessions**. The same operations are in the [API](API.md) under `/api/v1/me`. An
administrator has other means for somebody else's account: they can end its sessions, delete it, issue a reset link for
a new password and remove its authenticator app ([Managing accounts](#managing-accounts)). The app's pages
for administrators do not let them change its name, see its sessions or download its data.

- **Change the name** that others see.
- **Change the password**, giving the current one. It ends the other sessions; the one the change comes from stays. An
  account without a password takes a first one only within 5 minutes of signing in. A wrong current password counts as a
  failed sign-in ([Signing in](#signing-in)).
  When an administrator changes or removes their password, or signs out everywhere, the unused invites and reset links
  that they issued end too, and have to be issued again.
- **Protect the password** with an authenticator app under **Security** ([Authenticator app](#authenticator-app)).
- **Add passkeys, and remove the password**, under **Security** too
  ([Passkeys and removing the password](#passkeys-and-removing-the-password)).
- **Link and unlink identities** of identity providers under **Linked identities** ([Linked sign-in](#linked-sign-in)).
- **See the active sessions** under **Sessions**: the device, the address, and when it was signed in and last used,
  with the current one marked. **Sign out everywhere** asks first and ends all of them, the current one included. There
  is no way to end one other session alone.
- **Download their data** as one archive ([DATA-EXPORT](DATA-EXPORT.md)).
- **Delete the account** with everything it owns, for good: by typing `DELETE` and giving the password, or, without a
  password, within 5 minutes of signing in. The last administrator with an active account cannot.

### Signing in again

These changes need a sign-in within the last 5 minutes: a first password, the deletion of an account without a password
(of any account while [password sign-in is off](#password-sign-in-turned-off)), every change of the authenticator app,
adding and removing a passkey, and removing the password. So do the changes of an administrator that could give somebody
a lasting way in: an invite, a reset link, enabling an account, removing somebody's authenticator app, adding or changing
an identity provider, and turning password sign-in on or off. Disabling or deleting an account and ending its sessions do
not, so that an administrator can react at once.

When the sign-in is older, nothing is changed, and the page says what to do. A user who could sign in again, with their
password, a passkey or an identity at an enabled provider, is offered to sign out, sign in and come back to the page,
also by way of the provider; with an authenticator app the password takes a code too, which the page says.

A user without any such way, because their browser cannot use passkeys and they have neither a password that counts nor
a linked identity at an enabled provider, could not sign in again there, so they are told to stay signed in and whom to
ask: for a password reset link, or, while [password sign-in is off](#password-sign-in-turned-off), to turn it on. The
same is said before **Sign out everywhere**, which stays possible, and **Sign out** in the account menu asks such a user
first. When the server does not say whether the user could sign in again, the page takes it that they could not.

## Authenticator app

A user with a password can protect it with an authenticator app, one that shows codes of six digits that change every
30 seconds (TOTP). It is set up and managed under **Settings**, **Security**, in the account menu; the same operations
are in the [API](API.md) under `/api/v1/me`. Every change needs a sign-in within the last 5 minutes
([Signing in again](#signing-in-again)).

- **Set it up.** **Set up an authenticator app** shows the key, as a QR code to scan and as text to type, this once.
  Enter the code that the app then shows and choose **Turn it on**; until then signing in does not change. That ends the
  other sessions of the user and shows ten recovery codes, again this once, to copy or to download. The page keeps them
  until **I have saved the codes**, and asks before it is left with them.
- **Sign in.** A right password, or a reset link, then signs nobody in yet: the code of the app, or a recovery code, is
  asked for, for 10 minutes. After that the person starts again with the password. A code works once, the codes of the
  neighbouring half-minutes are accepted, and a wrong one counts as a failed sign-in ([Signing in](#signing-in)). A
  passkey asks for no code.
- **Recovery codes** stand in for the app, each of them once. A sign-in with one says how many are left before it goes
  on, and so does the Security page. **Make new recovery codes** replaces all earlier ones with ten new ones and
  ends the other sessions.
- **Remove it** with **Remove the authenticator app**, which removes its recovery codes too and ends the other sessions. The
  password alone then signs in.

The service keeps the key encrypted and only the hashes of the recovery codes; the [export](DATA-EXPORT.md) says whether
an app is set up, and never holds its key or its recovery codes.

### A lost phone

- **With a passkey**, sign in with it, which asks for no code. Under **Security**, remove the app and set it up on the
  new phone.
- **With a recovery code**, sign in with it in place of the code. Under **Security**, remove the app straight away and
  set it up on the new phone. Later than 5 minutes after signing in, that takes another sign-in and another recovery
  code.
- **Still signed in somewhere, but without a recovery code**, stay signed in: signing in again would take a code. Ask an
  administrator to remove the app.
- **Without either**, ask an administrator. Under **Settings**, **Users**, they choose **Manage** on the account, then
  **Remove authenticator app**. That ends every session of the account, and the password alone signs in, so that the app
  can be set up again. An administrator removes their own app under **Security**, like any user.
- **When no administrator can sign in**, the operator removes the app on the command line
  ([TROUBLESHOOTING](TROUBLESHOOTING.md#an-authenticator-app-is-lost)).

Whoever asks for a removal must be the holder of the account, as the password alone signs in afterwards.

## Passkeys and removing the password

A passkey signs a user in with the fingerprint, face or PIN of a device, or of a password manager that holds passkeys. It
asks for no email address, no password and no code, and the device has to verify the person. It is added and managed under
**Settings**, **Security**; the same operations are in the [API](API.md) under `/api/v1/me`.

Passkeys belong to the host name of [`PUBLIC_URL`](CONFIGURATION.md#settings). An instance that is reached by an IP
address, or by a name without a dot other than `localhost`, cannot have them, and neither can a browser that is too old.
The sign-in page then offers no button, and the Security page says so.

- **Add one.** Give it a name of up to 80 characters, choose **Add a passkey** and confirm on the device. A user can have
  up to 20. A device that already holds a passkey of the account makes no other one. Closing the dialog of the device
  changes nothing.
- **Sign in** with **Sign in with a passkey** on the sign-in page. Every refused passkey gets the same answer, also that
  of a disabled account. One client address (for IPv6, one `/64` network) can have 100 such sign-ins under way at once;
  each is over after 5 minutes.
- **Rename or remove** one in its entry, which says when it was added and last used. Removing asks first and ends the
  other sessions. The device may go on offering the passkey until it is deleted there.

Adding and removing need a sign-in within the last 5 minutes ([Signing in again](#signing-in-again)).

### Removing the password

A user who has a passkey or a linked identity at an enabled provider can choose **Remove the password**. The
authenticator app and the recovery codes go with it, as they protect nothing but the password, and the other sessions
end. A first password can be set again under **Account**, within 5 minutes of signing in.

The last way of an account to sign in cannot be removed: not the password of an account without a passkey or a linked
identity, and likewise not the only passkey or identity of an account that has nothing else.

Whoever has no password and loses every device with their passkeys asks an administrator for a
[reset link](#managing-accounts), which gives the account a password again.

### After a change of the host name

Passkeys made for the old host name stop working at the new one, and nothing can move them. Accounts with a password sign
in as before. Everybody else needs a password reset link, from an administrator or, when no administrator can sign in,
from the operator on the command line ([A forgotten password](DEPLOYMENT.md#a-forgotten-password)).

The old passkeys stay listed, and the service still counts them as ways to sign in: it lets a user remove their password
while they have nothing but passkeys that work no more. After such a change, add new passkeys and remove the old ones
before removing a password.

## Signing in

A visitor who is not signed in is led to `/sign-in`, and after signing in back to the page they asked for. A wrong
password and an address without an account get the same answer.

Repeated failures are refused for a time. After 5 failed sign-ins for one address, or 50 from one client address (for
IPv6, one `/64` network), within 15 minutes, further attempts are refused without the password being checked, for a
minute at first and up to 15 minutes. A browser in which somebody was signed in to the account during the last year has
its own count of 5, so a stranger who keeps the account refused does not keep its owner out there. The service knows
that browser by the cookie `__Host-tonesmith_browser`, which stays after signing out and signs nobody in. In a new
browser a passkey, a provider or a reset link still works. Which address a request comes from depends on `TRUSTED_PROXIES`
([Trusted proxies](CONFIGURATION.md#trusted-proxies)). When very many people sign in at the same moment, some are told
that the service is busy and to try again; that attempt does not count as a failure
([`PASSWORD_CHECKS`](CONFIGURATION.md#settings)). [Metrics](OBSERVABILITY.md#metrics) count the outcomes, and
[TROUBLESHOOTING](TROUBLESHOOTING.md#everybody-is-refused-with-throttled) says what to do when everybody is refused.

## Linked sign-in

People can also sign in with an identity from an OpenID Connect provider, once it is linked to their account. Nobody
gets an account by signing in with a provider: an account still starts with a link. An administrator adds the providers;
users link and unlink their identities under **Settings**, **Linked identities**, sign in with **Sign in with ...** on
the sign-in page, and join an invite with **Join with ...** on the page of the link.

### Connecting a provider

For a provider at `https://id.example.com` and an instance at `https://tonesmith.example.com`:

1. In ToneSmith, open **Settings**, **Identity providers**, and choose **Add identity provider**. Type a name, such as
   `Example ID`, which the sign-in button shows, and a slug, such as `example`. The dialog shows the redirect address,
   `https://tonesmith.example.com/auth/oidc/example/callback`, with **Copy address**.
2. At the provider, register a confidential client for the authorization code flow with that redirect address. It gives
   you a client ID and a client secret.
3. Back in the dialog, enter the issuer URL (`https://id.example.com`), the client ID and the client secret, and choose
   **Add provider**.
4. Link your own identity under **Linked identities** and sign in with it once, in another browser or after signing out,
   to see that it works.

Each user then links their identity, or joins with one through an invite. The sign-in itself is the browser's: it starts
at `/auth/oidc/<slug>/start`, with `intent` set to `signin`, `invite` or `link`, and ends in the app, or on `/sign-in`
with a code in `error`, which the page puts into words. A link that fails is told on **Linked identities**. Someone whose
join failed is told to open the invite link again, as the sign-in page's links do not join. After a sign-in through a
provider the user is led to the page they asked for, which the browser keeps for the tab meanwhile.

### What the provider must offer

- Discovery at `<issuer>/.well-known/openid-configuration` that reports exactly the issuer you configure, over HTTPS.
  The service fetches it and the provider's signing keys, so the instance needs outbound HTTPS access to the provider.
  Discovery is cached for an hour; each request to the provider times out after 10 seconds, and fetching discovery or
  the keys is tried up to three times.
- The authorization code flow with PKCE (`S256`) for a confidential client, authenticated with `client_secret_basic` or
  `client_secret_post`. The token endpoint that discovery names must answer itself: the service follows no redirect
  there, because that would take the client secret elsewhere.
- ID tokens signed with an asymmetric algorithm (RSA, RSA-PSS, ECDSA or EdDSA). Unsigned tokens and HMAC algorithms are
  refused.

### Changing a provider

**Settings**, **Identity providers** lists each provider with its redirect address, and offers **Edit**, **Disable** or
**Enable**, and **Delete**; **Disable** and **Delete** ask first. The same operations are in the [API](API.md) under
`/api/v1/admin/identity-providers`.

The fields are the slug (lower-case letters, digits and hyphens, up to 40), name, issuer URL, client ID, client secret,
scopes (`openid email profile` when none are given) and whether it is enabled. The redirect address is
`<PUBLIC_URL>/auth/oidc/<slug>/callback`, so a new slug changes it: register the new one at the provider first.

The client secret is write-only. It is stored encrypted, as the instance secret setting `oidc.<slug>.client_secret`,
under `ENCRYPTION_KEYS` ([Settings](CONFIGURATION.md#settings)), and is never shown or logged: the page only says
whether one is set. A change without one keeps the stored secret, which moves with a new slug; one that the configured
keys cannot decrypt cannot move, and the change asks for a new one. A provider without a client secret cannot be used to
sign in.

The service refuses to disable or delete a provider while it is the only way an active account can sign in: with no
password that counts, no passkey and no identity at another enabled provider. Disabled accounts do not count, except
that a disabled provider is not deleted while an active account linked through it has no other way in. While password
sign-in is off, the last enabled provider cannot be disabled or deleted either. Deleting a provider removes the
identities linked through it and its client secret.

The issuer is set when the provider is added and cannot be changed: an identity linked at one issuer does not sign in at
another, also when only the address of the provider moved. To move, add a provider for the new issuer, let people link
their identity there, then delete the old one.

### Linking and signing in

- A link starts only from a page of the instance itself, so that no other site and no message can start it
  ([Cross-site requests](SECURITY.md#cross-site-requests)), and needs a sign-in within the last 5 minutes. Each user
  links at most one identity per provider, and an identity belongs to one account.
- An account is found by the provider's issuer and subject only, never by the email address that the provider reports.
  A sign-in with an identity that is not linked is refused, also when its email address belongs to an account.
- The provider is asked to have the user sign in there again when their sign-in is older than a minute (`max_age`). When
  it reports an older one all the same (`auth_time`), the user is signed in, but not
  [recently](#signing-in-again) ([what this does not cover](SECURITY.md#what-is-not-covered)).
- In a browser that is signed in, a sign-in does nothing but open the home page. To change the account, sign out first.
- An invitee can join with a provider instead of choosing a password. That works only from the page of
  the invite link, in the browser that shows it: the page puts the invite's token into a cookie that lasts 10 minutes,
  which the sign-in at the provider needs, and nothing in the address of that sign-in names the invite. As with a link,
  no other site can start it.
- Unlinking needs a sign-in within the last 5 minutes too and ends the other sessions of the user. The last way a user has to sign in cannot be removed.
- A password reset keeps the linked identities, and the page that completes it lists them with the passkeys.

### When a provider fails

A provider that is down, slow or misconfigured does not affect password sign-in: the enabled providers are listed from
the stored configuration without contacting them. A sign-in at a provider that cannot be reached, or that has no usable
client secret, leads to `/sign-in?error=provider_unavailable`. The service logs a failure of a provider as
`identity provider failed`, with the provider's slug in `provider` and the kind of failure in `error_class`
(`provider_unavailable`, `token_endpoint_redirected`, `client_secret_missing`, `code_rejected`, `invalid_id_token` or
`state_mismatch`), never with anything from the provider's answer. Anybody can cause such failures, so each instance logs
one kind of failure of one provider at most once a minute; [the metrics](OBSERVABILITY.md#metrics) count all of them.
`client_secret_missing` means that the provider has no client secret, or one that the configured encryption keys cannot
decrypt: give the provider a new one, or restore the key.

While a provider does not answer, the service does not ask it again for every sign-in: for 5 seconds after a failure,
people who are signed out get the same answer at once. A link, and the first sign-in after the provider is saved, ask it
again.

At most 100 sign-ins through providers can be in progress for one client address (for IPv6, one `/64` network), as
anybody can start one without an account and each is stored until the browser comes back or 10 minutes have passed. Over
it, a start leads to `/sign-in?error=throttled`; password sign-in is not affected. People behind one address share the
limit. If `throttled` rises with `method="oidc"` while few people sign in, check that `TRUSTED_PROXIES` lists your
reverse proxy ([Trusted proxies](CONFIGURATION.md#trusted-proxies)).

## Password sign-in turned off

An instance can have password sign-in turned off, which leaves passkeys and identity providers as the ways in. Turning it
off takes an enabled identity provider and an administrator who can sign in without a password; users who cannot are
locked out until it is on again, and sessions that exist stay. While it is off:

- signing in with a password is refused, also the code step of a sign-in that started before, without saying whether the
  address has an account;
- no password is set or changed: not under **Account**, not through an invite or a reset link, which stay open, and no
  reset link is issued. A setup link still works, as its administrator has no other way in;
- wherever a signed-in user would give their password, a sign-in within the last 5 minutes is asked for
  ([Signing in again](#signing-in-again)).

An administrator turns it off and on again in the web app, under **Settings**, **Instance settings**. Before turning it
off, the page says how many users could not sign in while it is off, and when this administrator cannot turn it off, why:
no identity provider is enabled, or they have neither a linked identity at an enabled one nor a passkey. Turning it off
asks first; turning it on does not. In the [API](API.md) it is the instance setting `auth.password_sign_in`, set under
`/api/v1/admin/settings` and reset to on with `DELETE`; `GET /api/v1/admin/password-sign-in` says what the page shows,
and a refusal is `409` with the code `no_enabled_provider` or `admin_identity_required`.

While it is off, the web app offers no password: the sign-in page has no form, an invite offers the providers, a reset
link says why it cannot be used now, **Account** and the deletion of an account ask for none, **Security** says that the
password signs nobody in, and no reset link is offered under **Users**.

The stored passwords are kept and work again once it is on. The operator can always turn it on
([TROUBLESHOOTING](TROUBLESHOOTING.md#nobody-can-sign-in)).

## Sessions and signing out

A session ends after `SESSION_IDLE_TIMEOUT` without use, after `SESSION_ABSOLUTE_TIMEOUT` from the sign-in however busy
it is ([Settings](CONFIGURATION.md#settings)), at sign-out and when somebody signs in in the same
browser. A sign-out everywhere and the deletion of the account
end all sessions of the user ([Your own account](#your-own-account)).

So that nobody stays signed in by a way that is gone, the other sessions of the user also end when they change or remove
the password, set up or remove an authenticator app, make new recovery codes, remove a passkey or unlink an identity.
Disabling or deleting an identity provider ends the sessions of everybody who linked an identity through it, except the
administrator who does it.

The button with your name, in the top bar of every page, opens the account menu: whose account it is, **Settings**, the
theme and **Sign out**. Under Settings an administrator also finds **Users**, **Identity providers**, **Instance
settings**, **Libraries** and **Security events**. Signing out ends the session of this
browser; sessions of other devices go on. When it fails, the menu says so and you stay signed in.

A page that was left open learns of a change with its next request, such as **Sign out**:

- When its session has ended meanwhile, for instance by a sign-out in another tab, it says so and leads to the sign-in
  page, and back afterwards.
- When another account has signed in in the same browser, nothing is changed for that account, and its data is not
  downloaded from a page of yours: the page is loaded anew for it and says why. This holds for every change and for
  **Download my data**.

A browser that is signed in cannot use a one-time link: the page of the link names the account and asks you to sign out
first, then to open the link again.

## Cloudflare Access as the login

An instance that only a few people use, behind a Cloudflare Tunnel, can leave the login to
[Cloudflare Access](https://developers.cloudflare.com/cloudflare-one/access-controls/). People then sign in once, at
Access, and are in ToneSmith. It is off by default and meant for an instance that is not public: for an open one, use
the built-in login, which is also the only one that has invites.

### Turning it on

1. Put the hostname of the instance behind the tunnel ([Cloudflare Tunnel](DEPLOYMENT.md#cloudflare-tunnel)).
2. In Access, add a self-hosted application for the whole hostname, without a path, and a policy that allows the people
   who may use it. Add no policy with the action Bypass or Service Auth: such requests carry no person and are refused.
3. Set these and restart the service:

```text
TONESMITH_EXTERNAL_AUTH=cloudflare-access
TONESMITH_EXTERNAL_AUTH_TEAM=example
TONESMITH_EXTERNAL_AUTH_AUDIENCE=<the AUD tag of the application>
TONESMITH_EXTERNAL_AUTH_USERS=admin@example.com,member@example.com
```

The service does not start while one of them is missing or an address of `ADMIN_EMAILS` is not among the users. It needs
to reach `https://<team>.cloudflareaccess.com` over HTTPS, for the keys that Access signs with.

### What changes

- **Every request needs the token of Access**, those for pages and files too; only the two health probes do not. The
  service checks its signature, team, application and expiry itself, so a request that reaches the service past Access
  is refused. The header with the plain email address is ignored, because anybody could write it.
- **Who may use the instance is in `EXTERNAL_AUTH_USERS`**, on top of the policy in Access: a person needs both. The
  account is found by the email address, or created with the first visit. Somebody who is not in the list, or whose
  account is disabled, sees a page that says they have no access.
- **The built-in login does not exist**: no password, passkeys, authenticator app, linked identities, sessions, invites,
  reset links or identity providers. The app hides them and the server refuses them. There is no "Sign out" either:
  signing out of Access would end the sessions of all your applications there. The instance setting for password sign-in
  can still be changed through the API; it has no effect until the instance goes back to the built-in login.
- **Deleting your own account** takes the typed `DELETE` alone. The next visit of somebody who is still in the list
  creates a new, empty account.
- **When the session at Access ends**, an open page says so. Signing in again in another tab is enough to go on with it;
  reloading it works as well, but loses what is not saved. How long a session lasts is set in Access.
- Administrators are still those of `ADMIN_EMAILS`.

The security events record a sign-in (`sign_in_succeeded` with the method `cloudflare_access`) when a request brings a
token that is newer than the last one recorded. Refused people are not recorded there: Access has its own log, and the
service logs them ([OBSERVABILITY](OBSERVABILITY.md#logs)).

### Adding and removing people

Change `EXTERNAL_AUTH_USERS`, and the policy in Access, and restart. Removing a person locks them out and deletes
nothing: their account and their data stay. Disable or delete the account under **Settings**, **Users** to end that too.

An email address is the account. When a person gets another address, they get another, empty account.

### Going back to the built-in login

Remove `EXTERNAL_AUTH` and restart. Accounts and data stay, and everything of the built-in login is as it was before:
passwords and passkeys work again, and so do sessions and invites that have not expired. An account that was created
through Access has no password yet. The operator prints a link that sets one:

```bash
docker compose exec tonesmith /tonesmith admin reset-link --email member@example.com
```

The link works once, for `RESET_LINK_TTL`, and is a credential. When password sign-in was turned off before, the command
says so: turn it on first ([Nobody can sign in](TROUBLESHOOTING.md#nobody-can-sign-in)). Remove the application in
Access when the instance is to be reachable without it.

## Security events

**Settings**, **Security events** shows an administrator what happened to the accounts, newest first: the time, what
happened, who did it, to whom, for a changed setting or identity provider which, and the address of the client it came
from. **Load more** goes on to older events. **Operator command** marks what was done on the command line. Nobody else
can read the events.

| Kind | Recorded when |
|---|---|
| `sign_in_succeeded`, `sign_in_failed`, `signed_out` | Somebody signed in, failed to, or signed out. |
| `sessions_ended` | All sessions of a user were ended, by the user or an administrator. |
| `invite_issued`, `invite_revoked`, `invite_used` | An invite was issued, revoked, or used to join. |
| `setup_link_issued` | The operator printed the setup link of an administrator. |
| `reset_link_issued`, `reset_link_revoked` | A password reset link was issued or revoked. |
| `password_changed`, `password_removed` | A password was set, changed or reset, or removed from the account. |
| `display_name_changed` | A user changed their name. |
| `user_disabled`, `user_enabled`, `user_deleted` | An administrator disabled, enabled or deleted an account. |
| `account_deleted` | A user deleted their own account. |
| `identity_linked`, `identity_unlinked` | An identity of a provider was linked or unlinked. |
| `instance_setting_changed`, `provider_changed` | A setting of the instance or an identity provider was changed. |
| `data_exported` | A user downloaded their data. |
| `authenticator_added`, `authenticator_removed` | An authenticator app was set up or removed. |
| `recovery_codes_created`, `recovery_code_used` | New recovery codes were made, or one was used to sign in. |
| `passkey_added`, `passkey_removed` | A passkey was added or removed. |
| `library_connected`, `library_disconnected` | An administrator connected a folder as the library of a user or of everyone, or disconnected it. Both are recorded when an administrator gives their own library to another user. |
| `library_shared`, `library_unshared` | An administrator shared a library with everyone, after confirming the right to, or made a shared one that of a single user. |
| `library_adding_allowed`, `library_adding_ended` | An administrator allowed the user of a library to add files to its folder, or ended that. |

What anybody can repeat without an account is recorded in bounded number, not one by one. Events are kept for 180 days.

# Authentication

How people sign in to a ToneSmith instance. It describes what works today; accounts are not finished
([ROADMAP](ROADMAP.md)).

## Accounts

A user signs in with their email address and password, or with a passkey
([Passkeys and removing the password](#passkeys-and-removing-the-password)).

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
  says until when, and offers **Revoke reset link**.
- **Sign somebody out everywhere.** **End sessions**. It also ends the unused invites and reset links that they issued.
  They may sign in again.
- **Keep somebody out for a time.** **Disable** signs them out everywhere, ends their open reset link and the
  invites and reset links they issued, and refuses their sign-in until **Enable**.
- **Remove somebody.** **Delete account** removes the account and everything it owns, for good.

**Manage** also says how the account can sign in: with a password, a passkey or both. An administrator cannot see or
remove the passkeys of somebody else; **Disable** keeps a passkey out as it keeps the password out.

An administrator sees the data of an account only, never what the user owns. They cannot disable or delete their own
account there, or issue themselves a reset link: they change their password under **Account**. The last administrator with
an active account stays. They can also remove the authenticator app of a user who has lost it
([Authenticator app](#authenticator-app)).

## Your own account

A signed-in user looks after their own account under **Settings**, in the account menu: under **Account**,
**Security** and **Sessions**. The same operations are in the [API](API.md) under `/api/v1/me`. An administrator has
other means for somebody else's account: they can end its sessions, delete it, issue a reset link for a new password and
remove its authenticator app ([Managing accounts](#managing-accounts)). They cannot change its name, see its sessions or
download its data.

- **Change the name** that others see.
- **Change the password**, giving the current one. It ends the other sessions; the one the change comes from stays. An
  account without a password takes a first one only within 5 minutes of signing in. A wrong current password counts as a
  failed sign-in ([Signing in](#signing-in)).
  When an administrator changes or removes their password, or signs out everywhere, the unused invites and reset links
  that they issued end too, and have to be issued again.
- **Protect the password** with an authenticator app under **Security** ([Authenticator app](#authenticator-app)).
- **Add passkeys, and remove the password**, under **Security** too
  ([Passkeys and removing the password](#passkeys-and-removing-the-password)).
- **See the active sessions** under **Sessions**: the device, the address, and when it was signed in and last used,
  with the current one marked. **Sign out everywhere** asks first and ends all of them, the current one included. There
  is no way to end one other session alone.
- **Download their data** as one archive ([DATA-EXPORT](DATA-EXPORT.md)).
- **Delete the account** with everything it owns, for good: by typing `DELETE` and giving the password, or, without a
  password, within 5 minutes of signing in. The last administrator with an active account cannot.

### Signing in again

These changes need a sign-in within the last 5 minutes: a first password, the deletion of an account without a password,
every change of the authenticator app, adding and removing a passkey, and removing the password. When the sign-in is
older, nothing is changed, and the page says what to do. A user who could sign in again is offered to sign out, sign in
with their password or a passkey and come back to the page; with an authenticator app the password takes a code too,
which the page says.

A user without a password whose browser cannot use passkeys could not sign in again there, so they are told to stay
signed in and to ask an administrator for a password reset link. The same is said before **Sign out everywhere**, which
stays possible, and **Sign out** in the account menu asks such a user first. When the server does not say whether the user
could sign in again, the page takes it that they could not.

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
  on, and so does the Security page. **Make new recovery codes** replaces all earlier ones with ten new ones.
- **Remove it** with **Remove the authenticator app**, which removes its recovery codes too. The password alone then
  signs in.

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
- **Rename or remove** one in its entry, which says when it was added and last used. Removing asks first and ends no
  session. The device may go on offering the passkey until it is deleted there.

Adding and removing need a sign-in within the last 5 minutes ([Signing in again](#signing-in-again)).

### Removing the password

A user who has a passkey can choose **Remove the password**. The authenticator app and the recovery codes go with it, as
they protect nothing but the password, and the other sessions end. A first password can be set again under **Account**,
within 5 minutes of signing in.

The last way of an account to sign in cannot be removed: not the password of an account without a passkey, and not the
only passkey of an account without a password.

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
minute at first and up to 15 minutes. Which address a request comes from depends on `TRUSTED_PROXIES`
([Trusted proxies](CONFIGURATION.md#trusted-proxies)). When very many people sign in at the same moment, some are told
that the service is busy and to try again; that attempt does not count as a failure
([`PASSWORD_CHECKS`](CONFIGURATION.md#settings)). [Metrics](OBSERVABILITY.md#metrics) count the outcomes, and
[TROUBLESHOOTING](TROUBLESHOOTING.md#everybody-is-refused-with-throttled) says what to do when everybody is refused.

## Sessions and signing out

A session ends after `SESSION_IDLE_TIMEOUT` without use, after `SESSION_ABSOLUTE_TIMEOUT` from the sign-in however busy
it is ([Settings](CONFIGURATION.md#settings)), and at sign-out. A change or the removal of the password, a sign-out
everywhere and the deletion of the account end sessions too ([Your own account](#your-own-account)), and so do the setup of an
authenticator app and its removal by somebody else ([Authenticator app](#authenticator-app)).

The button with your name, in the top bar of every page, opens the account menu: whose account it is, **Settings**, the
theme and **Sign out**. Under Settings an administrator also finds **Users**. Signing out ends the session of this
browser; sessions of other devices go on. When it fails, the menu says so and you stay signed in.

A page that was left open learns of a change with its next request, such as **Sign out**:

- When its session has ended meanwhile, for instance by a sign-out in another tab, it says so and leads to the sign-in
  page, and back afterwards.
- When another account has signed in in the same browser, nothing is changed for that account, and its data is not
  downloaded from a page of yours: the page is loaded anew for it and says why. This holds for every change and for
  **Download my data**.

A browser that is signed in cannot use a one-time link: the page of the link names the account and asks you to sign out
first, then to open the link again.

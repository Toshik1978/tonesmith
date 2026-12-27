# Authentication

How people sign in to a ToneSmith instance. It describes what works today; accounts are not finished
([ROADMAP](ROADMAP.md)).

## Accounts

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
session of the account and signs them in.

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

An administrator sees the data of an account only, never what the user owns. They cannot disable or delete their own
account, or issue themselves a reset link: they change their password under **Account**. The last administrator with
an active account stays.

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
it is ([Settings](CONFIGURATION.md#settings)), and at sign-out.

The button with your name, in the top bar of every page, opens the account menu: whose account it is, the theme and
**Sign out**, and for an administrator **Settings**. Signing out ends the session of this browser; sessions of other devices go on. When it fails, the menu
says so and you stay signed in.

A page that was left open learns of a change with its next request, such as **Sign out**:

- When its session has ended meanwhile, for instance by a sign-out in another tab, it says so and leads to the sign-in
  page, and back afterwards.
- When another account has signed in in the same browser, nothing is changed for that account: the page is loaded anew
  for it and says why.

A browser that is signed in cannot use a one-time link: the page of the link names the account and asks you to sign out
first, then to open the link again.

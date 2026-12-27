# Quickstart: Accounts

How to check by hand and by command that the feature works. Fields and rules are in [contracts](./contracts/README.md)
and [data-model.md](./data-model.md).

## Before

The tools of `.mise.toml`, Docker for the development database, and `.env` made from `.env.example` (it has a made-up key
and `admin@example.com` as the administrator).

```text
task dev                 # http://localhost:5183
task dev:setup-link      # prints the link of the first administrator
```

## Walk through

| # | Do | Expect |
|---|---|---|
| 1 | Open the printed link, choose a name and the password `password1234`, then a better one | The first is refused with the reason, the second signs you in |
| 2 | Open the link again | It is no longer valid |
| 3 | Settings → Users: invite `member@example.com`; open the link in a private window | The person joins as an ordinary user and sees no administrator page |
| 4 | As the member, change the password with a second browser signed in | The second browser is signed out |
| 5 | Sign in with a wrong password five times | The next try is refused for a minute, with the right password too |
| 6 | Settings → Security: set up an authenticator app, sign out, sign in | A code is asked; a recovery code works once in its place |
| 7 | Add a passkey, sign out, sign in with it | No address, password or code is asked |
| 8 | As the administrator, disable the member | The member's next click leads to the sign-in page, and signing in is refused |
| 9 | Settings → Identity providers: add one and link it under Linked identities; Settings → Instance settings: turn password sign-in off | Before the link the page says why it cannot; after it, it asks and turns it off; the sign-in page has no password field |
| 10 | `go run ./cmd/tonesmith admin enable-password-sign-in` | `password sign-in is now on`; the old password works |
| 11 | Download the data, then delete the member's account | The archive has the documented files and no secret; the account is gone from Users |
| 12 | Settings → Security events | Everything above is there |

## Encryption keys

Put a new key first in `TONESMITH_ENCRYPTION_KEYS`, restart, wait for the log entry that all secrets are under it, remove
the old key and restart: step 6 still works. With a changed key under an old ID the service refuses to start and names
the ID.

## Cloudflare Access

Needs a real team, so it is checked by hand only on an installation; the automated tests sign tokens of a made-up team.
With the four `EXTERNAL_AUTH` variables set and no Access in front, every page must be refused and `/healthz/live` must
answer.

## Commands

```text
go test -race ./internal/<package>/...    # after a task
task check                                # at the end of the feature
task test:e2e                             # at the end of the feature
```

# Troubleshooting

What to do when an instance does not behave. The messages quoted here are the ones the service writes to its log (see
[Logs](OBSERVABILITY.md#logs)): one JSON object per line on stdout, which the runtime of your container shows, for
example `docker logs tonesmith`.

## The service does not start

The command exits, and its exit code says which kind of problem it is (see [Exit codes](DEPLOYMENT.md#exit-codes)).

### Exit code 2: a setting is wrong

**What you see.** `tonesmith serve: invalid configuration:` and a list with one line for every problem, each naming the
variable, for example `required environment variable "TONESMITH_DATABASE_URL" is not set`.

**What to do.** Fix each line. The service reports all problems together and never shows the values of `DATABASE_URL` and
`ENCRYPTION_KEYS`. [Configuration](CONFIGURATION.md) has the settings with their limits.

### Exit code 2: a secret file cannot be read

**What you see.** The same list, with a line such as `TONESMITH_DATABASE_URL_FILE: cannot read the file: permission
denied`.

**Why.** In the image the service runs as the user `65532`, and a file that belongs to root with mode `0600` is closed to
it. The message does not show what you gave the variable, because that might be the secret itself.

**What to do.** Give the file to that user ([Secrets from files](DEPLOYMENT.md#secrets-from-files)). For `no such file or
directory`, check that the variable holds the path of the file as the container sees it, and not the secret.

### Exit code 1: the database

**What you see.** A line such as `opening the database: connecting to the database: failed to connect to ...` with the
reason the database gave. Or `applying migrations:` with `permission denied`. Or `the PostgreSQL server is too old`,
with its version. Or `a newer version of ToneSmith has migrated the database`, with two migration numbers.

**What to do.** Check the address in `DATABASE_URL`, that the database exists and that the role may use it
([Create the database](DEPLOYMENT.md#create-the-database)). ToneSmith needs PostgreSQL 17 or newer. For
`permission denied` while migrating, see [Migrations as a separate step](DEPLOYMENT.md#migrations-as-a-separate-step).
When a newer version has migrated the database, start that version again, or restore the backup taken before the upgrade
and then start the older one ([Upgrades](DEPLOYMENT.md#upgrades)).

### Exit code 1: an encryption key

**What you see.** `tonesmith serve: verifying the encryption keys:` and a line for each problem, naming the ID of the key:
`wrong encryption key` or `missing encryption key`.

**Why.** For a wrong key, `ENCRYPTION_KEYS` has other bytes under that ID than the database was first used with. For a
missing one, a stored secret is encrypted under an ID that is not listed.

**What to do.** Put the key back as it was, under the same ID, keeping any new key as a further entry. A database
restored from a backup needs the keys of the time of the backup. A new key needs a new ID. If the key is gone for good,
see [A lost key](ENCRYPTION-KEYS.md#a-lost-key).

## It starts but is not ready

**What you see.** `/healthz/ready` answers `503` while `/healthz/live` still answers `200`. In the log there is a warning
`not ready` with an `error` that says why.

**Why.** The service is ready when the database answers a query within 2 seconds. It has stopped answering, or it answers
too slowly (the error then ends with `context deadline exceeded`).

**What to do.** Fix what the `error` names. The service writes `not ready` once, when readiness is lost, and
`ready again` once, when it returns, however often the probe asks.

## Every request is refused with `misdirected_request`

**What you see.** The answer is `421` with the code `misdirected_request`, while the health probes pass. The log has
`request for another host refused` with the `host` the request named.

**Why.** The service answers only requests for the host of `PUBLIC_URL`
([Cross-site requests](SECURITY.md#cross-site-requests)).

**What to do.** Compare the `host` of the log entry with `PUBLIC_URL`.

- The address of the container or of the machine, such as `10.0.0.5:8080`: the reverse proxy puts its upstream in place
  of the host the browser asked for. Make it pass the host on ([Reverse proxy](DEPLOYMENT.md#reverse-proxy)).
- Another name or port: open the instance at `PUBLIC_URL`, or correct `PUBLIC_URL` and restart.
- In development, `127.0.0.1:5183`: open <http://localhost:5183>, the address of `TONESMITH_PUBLIC_URL` in `.env`.

## Every change is refused with `cross_site_request`

**What you see.** Reading works, and everything that changes something is answered with `403` and the code
`cross_site_request`. The log has `cross-site request refused` with the `method`, the `sec_fetch_site` and the `origin`.

**Why.** A request that is not a read must not come from a page of another site
([Cross-site requests](SECURITY.md#cross-site-requests)).

**What to do.** Read the log entry.

- `origin` is another address than `PUBLIC_URL`: open the page at `PUBLIC_URL`.
- `sec_fetch_site` is `same-site` or `cross-site`: the request came from a page of another site. That is what the rule is
  for.
- A script that sends `Origin` or `Sec-Fetch-Site` must send what a page of the instance would. Without either it passes.
- A reverse proxy in front: check that it passes both headers on as the browser sent them.

## Everybody is refused with `throttled`

**What you see.** Signing in is answered with `429` and the code `throttled` for people who did not get their password
wrong. `auth_sign_in_total` counts `throttled`.

**Why.** After 50 failed sign-ins from one address within 15 minutes, that address is blocked, for a minute at first and
up to 15 minutes. Behind a reverse proxy that is not in `TRUSTED_PROXIES`, every client has the address of the proxy,
so the failures of all of them count together. The log then has `ignoring X-Forwarded-For from a peer that is not a
trusted proxy`, once after a start, with the `peer`.

**What to do.** List the proxy in `TRUSTED_PROXIES` ([Trusted proxies](CONFIGURATION.md#trusted-proxies)) and restart.
The block on the old address ends by itself and no longer concerns anybody. One account that is refused while others
sign in has had 5 failures of its own: wait as long as the header `Retry-After` of the answer says, or use a browser in
which the account was signed in before, which has a count of its own.

## A password is forgotten

The operator issues a link that sets a new one:
`docker compose exec tonesmith /tonesmith admin reset-link --email admin@example.com`
([A forgotten password](DEPLOYMENT.md#a-forgotten-password)). The link works even while sign-in is refused with
`throttled` after wrong passwords, for it asks for no old password, and it signs its holder in unless the account has an authenticator
app. The block itself stays: the code of the app, or the new password elsewhere, may be refused until it ends.

## Nobody can sign in

While password sign-in is off, only passkeys and identity providers sign people in, so a provider that is down or set up
wrongly, or a lost device, can lock everybody out. The operator turns password sign-in on again:
`docker compose exec tonesmith /tonesmith admin enable-password-sign-in`

It prints `password sign-in is now on`, or `password sign-in is already on` when it was, and exits 0 either way. The
stored passwords work again, and sessions are not touched. It exits 2 when a setting is wrong, and 1 when the database or
its schema is not usable. It runs while the service runs, applies no migrations and needs neither the provider nor the
keys that the stored secrets were encrypted with. The security event `instance_setting_changed` it records names nobody
who acted.

Then sign in with a password, mend the provider under **Settings**, **Identity providers**
([Linked sign-in](AUTHENTICATION.md#linked-sign-in)), and turn password sign-in off again under **Instance settings**
if you want it off. Somebody without a password, or who forgot it, gets a reset link
([A forgotten password](DEPLOYMENT.md#a-forgotten-password)).

When password sign-in is on and still nobody gets in, see [A password is forgotten](#a-password-is-forgotten),
[An authenticator app is lost](#an-authenticator-app-is-lost) and
[Everybody is refused with `throttled`](#everybody-is-refused-with-throttled).

## An authenticator app is lost

Somebody with neither their authenticator app nor a recovery code cannot finish signing in with their password. The
operator removes the app:
`docker compose exec tonesmith /tonesmith admin remove-authenticator --email admin@example.com`

It removes the app and its recovery codes, ends every session of the account and every sign-in that waits for a code,
and prints `authenticator app removed`. The password alone then signs in, so make sure that the person who asks is the
holder of the account. For an account without an app it prints `the account has no authenticator app` and ends no
session; a setup that still waits for its first code is deleted. Either way it exits 0. It exits 2 when `--email` is
missing or a setting is wrong, and 1 when no account has that address or the database or its schema is not usable. Like
`reset-link` it runs while the service runs and applies no migrations. The security event `authenticator_removed` it
records names nobody who acted. An administrator can remove the app of somebody else on the Users page
([Authenticator app](AUTHENTICATION.md#authenticator-app)).

## Cloudflare Access is the login and lets nobody in

**What you see.** After the login at Access a plain page says `Sign in to continue`, `You have no access` or
`Try again in a moment`, or the app says that your sign-in has ended again and again.

**Why and what to do**, by the page:

| The page says | Log entry | What to do |
|---|---|---|
| Sign in to continue | `request without a valid token of Cloudflare Access refused`, with the `reason` | The request came past Access, or with a token of another team or application. Compare `EXTERNAL_AUTH_TEAM` and `EXTERNAL_AUTH_AUDIENCE` with the application in Access: the AUD tag changes when the application is created anew. The application must cover the whole hostname, and none of its policies may have the action Bypass or Service Auth. Check the clock of the host too, because expiry is checked against it. |
| You have no access | `request of a person who is not in the list of users refused`, or none for a disabled account | Add the address with which the person signs in at Access to `EXTERNAL_AUTH_USERS` and restart, or enable the account under **Settings**, **Users**. |
| Try again in a moment | `fetching the keys of Cloudflare Access failed`, with the `error` | The service cannot fetch the keys of Access. From its host, open `https://<team>.cloudflareaccess.com/cdn-cgi/access/certs`; check DNS and outbound HTTPS. |

Each entry is written at most once a minute. To get in without Access, go
[back to the built-in login](AUTHENTICATION.md#going-back-to-the-built-in-login).

## A file cannot be added to a song

There is no log entry about any of these; the app tells the user.

### The server does not let 20 MB through at once

**What you see.** Adding a small file works. For a larger one the app says "The server does not let 20 MB through at
once", or after some attempts that the connection was lost. In the browser's tools the answer is `413`.

**Why.** A file is sent in parts of at most 20 MB, and the reverse proxy has a smaller limit for a request. nginx takes
1 MB unless told otherwise.

**What to do.** Raise the limit of the proxy to 20 MB ([Reverse proxy](DEPLOYMENT.md#reverse-proxy)). Where that is not
possible, put the file into the folder of the song yourself.

### Sending took too long or the server was restarted

**What you see.** The app says so while a file is sent, and that you should add it again. When all of it had gone out,
the app says that the file may have been added all the same.

**Why.** An unfinished file is removed when nothing of it came for 15 minutes, and when the service stops. What became
of a complete one is known for 15 minutes, and also only until the service stops. With several instances it also happens
when the parts of a file reach different ones.

**What to do.** Add the file again. When it may have been added, look at the song first. With several instances, let the
balancer keep a client with one of them ([Reverse proxy](DEPLOYMENT.md#reverse-proxy)).

### The folder cannot be written to

**What you see.** **Allow adding files**, or adding a file, is refused with "ToneSmith cannot make a file in this
folder" or "The file system of this folder has no hard links". Nothing was added.

**What to do.** Check [what such a folder needs](DEPLOYMENT.md#folders-to-which-files-are-added):

- The folder is mounted without `:ro`, and its disk is mounted and not full.
- The user `65532` may write to it. When it was allowed and a file is refused all the same, look at the rights of
  the folder of the song and of those above it: `Songs`, or the folder that is sorted as songs, and that of the artist.
- The file system has hard links.

## Asking for help

ToneSmith is a personal project without guaranteed [support](../README.md#support), so an answer may take long or not
come.

Open an issue on GitHub with the version (`tonesmith version`), what you did, what you saw and the log entries around it.
Take out host names, addresses and anything personal first: issues are public. A vulnerability goes to the
[security policy](../SECURITY.md) instead.

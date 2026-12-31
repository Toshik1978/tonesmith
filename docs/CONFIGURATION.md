# Configuration

Settings are environment variables with the prefix `TONESMITH_`, which the table below leaves out;
there is no configuration file. The table is the complete list of settings, defaults and limits.
The rules that matter when deploying:

- An empty variable counts as unset.
- Every setting also has a `_FILE` form (`TONESMITH_DATABASE_URL_FILE=/run/secrets/database_url`) that
  reads the value from a file, for Docker or Kubernetes secrets. Setting both forms of one setting
  is an error. The file is limited to 1 MiB and surrounding whitespace is trimmed. The service does
  not run as root, so the file must be readable by its user, `65532` in the image (see
  [Secrets from files](DEPLOYMENT.md#secrets-from-files)). The message about a file that cannot be used names the
  variable and why, and never shows the path, which might be the secret itself, put there by
  mistake.
- A variable with the prefix that is not a setting is ignored: check the spelling of a setting that
  seems to have no effect.
- Problems are reported together, one per line, naming the variable. The values of `DATABASE_URL` and
  `ENCRYPTION_KEYS` are never shown; a message about another value that does not parse, such as a duration, may quote it.
  An invalid or incomplete configuration makes the command exit with code 2.

## Settings

A duration is written like `336h`, `15m` or `30s`. `INVITE_TTL` applies to the invites that an administrator issues
([Accounts](AUTHENTICATION.md#accounts)), `RESET_LINK_TTL` to reset links, theirs and those that
[`admin reset-link`](DEPLOYMENT.md#a-forgotten-password) prints. The administrators are those for whom
[`admin setup-link`](DEPLOYMENT.md#the-first-administrator) prints a link, and who may use the operations for
administrators. A change of any setting, `EXTERNAL_AUTH_USERS` among them, takes effect when the service restarts. The
encryption keys are checked against the database too.

| Variable | Required | Default | Meaning |
|---|---|---|---|
| `DATABASE_URL` | yes | — | PostgreSQL connection URL (`postgres://user@host/db` or `postgresql://`) or a `key=value` string. Supply it as a secret; add `sslmode=require` (or stricter) when the database is not on a trusted network. |
| `PUBLIC_URL` | yes | — | The external base URL, for example `https://tonesmith.example.com`. It must be HTTPS, without credentials, path, query or fragment: the service needs a host (or subdomain) of its own. The service answers only requests for its host (and port), the health probes excepted, so a reverse proxy must pass that host on ([DEPLOYMENT](DEPLOYMENT.md#reverse-proxy)). A trailing slash is dropped, and `http://` is accepted only when `DEV` is `true`. Passkeys belong to its host name, so read [After a change of the host name](AUTHENTICATION.md#after-a-change-of-the-host-name) before you change it. |
| `ENCRYPTION_KEYS` | yes | — | Keys for encrypting secrets: comma-separated `id:base64key` entries, the first being the primary key. Each key is 32 random bytes in standard base64 (`openssl rand -base64 32` makes one). An ID is 1 to 64 letters, digits, `.`, `_` or `-`, and may not repeat. Keep the bytes of an ID unchanged: the start is refused when a key is not the one that its ID had before, or when a stored secret needs a key that is not listed. Supply it as a secret. To replace a key, see [Encryption keys](ENCRYPTION-KEYS.md#rotating-a-key). |
| `ADMIN_EMAILS` | yes | — | Comma-separated email addresses of the administrators, compared case-insensitively. Plain addresses only, without a display name, of at most 254 characters each; at least one. |
| `LISTEN_ADDR` | no | `:8080` | Public HTTP listener. A `host:port` address with a numeric port. |
| `METRICS_ADDR` | no | empty | Internal metrics listener, a `host:port` address with a numeric port such as `:9090`. Unset or empty, there is no metrics listener. See [Observability](OBSERVABILITY.md). |
| `LOG_LEVEL` | no | `info` | `debug`, `info`, `warn` or `error`. Upper-case spellings are accepted. |
| `TRUSTED_PROXIES` | no | empty | Networks of your reverse proxies, comma-separated CIDRs such as `10.0.0.0/8`; a single address needs `/32` (IPv4) or `/128` (IPv6). See [Trusted proxies](#trusted-proxies). |
| `SESSION_IDLE_TIMEOUT` | no | `336h` | How long a session may go unused; 1 h to 720 h. |
| `SESSION_ABSOLUTE_TIMEOUT` | no | `720h` | How long a session may last after sign-in; at least the idle timeout, at most 2160 h. |
| `INVITE_TTL` | no | `168h` | How long an invite link stays valid; 1 h to 720 h. |
| `RESET_LINK_TTL` | no | `24h` | How long a password-reset link stays valid; 15 m to 72 h. |
| `SHUTDOWN_TIMEOUT` | no | `30s` | Time allowed for a graceful stop; see [Stopping](DEPLOYMENT.md#stopping). A positive duration. |
| `DB_MAX_CONNS` | no | `10` | Size of the database connection pool. A whole number from 1 to 2147483647. |
| `PASSWORD_CHECKS` | no | `4` | How many passwords one instance may check at once. A whole number from 1 to 1000. |
| `EXTERNAL_AUTH` | no | empty | `cloudflare-access` lets Cloudflare Access in front of the service replace the built-in login; it then needs the three settings below. Empty, the built-in login is used and the three are ignored. Read [Cloudflare Access as the login](AUTHENTICATION.md#cloudflare-access-as-the-login) first. |
| `EXTERNAL_AUTH_TEAM` | with `EXTERNAL_AUTH` | — | The name of your team at Cloudflare Access: `example` for `example.cloudflareaccess.com`. |
| `EXTERNAL_AUTH_AUDIENCE` | with `EXTERNAL_AUTH` | — | The Application Audience (AUD) tag of the application in Access. Tokens of your other applications are refused by it. |
| `EXTERNAL_AUTH_USERS` | with `EXTERNAL_AUTH` | — | Comma-separated email addresses of everybody who may use the instance, under the rules of `ADMIN_EMAILS`, whose addresses must all be in it. |
| `LIBRARY_ROOTS` | no | empty | Folders of the server below which an administrator may connect libraries, under **Settings**, **Libraries**: absolute paths, comma-separated, so a path cannot hold a comma. `/` itself is not offered, so with `/` as the only entry there is nothing to choose from. Empty, no folder can be connected. The service needs the right to read them; mount them read-only unless files are to be added ([DEPLOYMENT](DEPLOYMENT.md#folders-for-the-library)). An entry that is not absolute refuses the start. One that is not a folder the service can reach when it starts is logged by its position in the list and does not stop it. |
| `HSTS` | no | `true` | Send `Strict-Transport-Security` for a year when `PUBLIC_URL` is HTTPS and `DEV` is off. Set `false` when your reverse proxy or CDN sends the header itself, so that one place decides. |
| `DEV` | no | `false` | Local development only. Allows an `http://` `PUBLIC_URL`. Never set it in production. |

### Trusted proxies

When a request comes from one of these networks, the client address is read from `X-Forwarded-For`: the rightmost entry
that is not itself a trusted proxy. When every entry of the header is a trusted proxy, the leftmost entry is used.
Otherwise, or when that header is missing or malformed, the address of the connection is used.

Sessions and security events record this address, and failed sign-ins are limited by it: after 50 failures from one
address within 15 minutes, its sign-ins are refused for a while. Behind a proxy that is not listed, every client has the
proxy's address: the failures of all of them count together, a few people's typos or one guesser can block the sign-in
of everybody, and the records name the proxy. The service logs a warning, once after a start, when `X-Forwarded-For`
arrives from a peer that is not listed. With several proxies in a row, list every one of them.

List only proxies you control, not a whole network that holds clients too: a client inside a listed range counts as a
proxy, so it can name any address it likes. Every proxy you list must append the address it received the request from to
`X-Forwarded-For`, or overwrite the header with that address. A proxy that passes the client's own header on unchanged
lets every client choose its address, and the service cannot detect it. [Reverse proxy](DEPLOYMENT.md#reverse-proxy)
says what Caddy and nginx need.

## The optional .env file

The image ships no `.env` file. When you run the binary outside the image, from a directory that holds a `.env`, it
reads that file, a convenience for development. A variable of the process wins over the same one in the file, also when
it is empty. An unreadable or malformed file stops the command with exit code 2. `.env.example` is the one for
development; see [Development](DEVELOPMENT.md#the-settings-of-the-development-service).

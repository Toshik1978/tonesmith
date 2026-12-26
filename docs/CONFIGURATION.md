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
- Problems are reported together, one per line, naming the variable. The value of `DATABASE_URL`
  is never shown; a message about another value that does not parse, such as a duration, may quote it.
  An invalid or incomplete configuration makes the command exit with code 2.

## Settings

| Variable | Required | Default | Meaning |
|---|---|---|---|
| `DATABASE_URL` | yes | — | PostgreSQL connection URL (`postgres://user@host/db` or `postgresql://`) or a `key=value` string. Supply it as a secret; add `sslmode=require` (or stricter) when the database is not on a trusted network. |
| `PUBLIC_URL` | yes | — | The external base URL, for example `https://tonesmith.example.com`. It must be HTTPS, without credentials, path, query or fragment: the service needs a host (or subdomain) of its own. The service answers only requests for its host (and port), the health probes excepted, so a reverse proxy must pass that host on ([DEPLOYMENT](DEPLOYMENT.md#reverse-proxy)). A trailing slash is dropped, and `http://` is accepted only when `DEV` is `true`. |
| `LISTEN_ADDR` | no | `:8080` | Public HTTP listener. A `host:port` address with a numeric port. |
| `METRICS_ADDR` | no | empty | Internal metrics listener, a `host:port` address with a numeric port such as `:9090`. Unset or empty, there is no metrics listener. See [Observability](OBSERVABILITY.md). |
| `LOG_LEVEL` | no | `info` | `debug`, `info`, `warn` or `error`. Upper-case spellings are accepted. |
| `SHUTDOWN_TIMEOUT` | no | `30s` | Time allowed for a graceful stop; see [Stopping](DEPLOYMENT.md#stopping). A positive duration, written like `30s` or `2m`. |
| `DB_MAX_CONNS` | no | `10` | Size of the database connection pool. A whole number from 1 to 2147483647. |
| `HSTS` | no | `true` | Send `Strict-Transport-Security` for a year when `PUBLIC_URL` is HTTPS and `DEV` is off. Set `false` when your reverse proxy or CDN sends the header itself, so that one place decides. |
| `DEV` | no | `false` | Local development only. Allows an `http://` `PUBLIC_URL`. Never set it in production. |

## The optional .env file

The image ships no `.env` file. When you run the binary outside the image, from a directory that holds a `.env`, it
reads that file, a convenience for development. A variable of the process wins over the same one in the file, also when
it is empty. An unreadable or malformed file stops the command with exit code 2. `.env.example` is the one for
development; see [Development](DEVELOPMENT.md#the-settings-of-the-development-service).

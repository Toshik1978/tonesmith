# Observability

How to tell whether a ToneSmith instance is healthy and what it is doing: its health endpoints, its metrics and its
log.

## Health

The public listener serves three endpoints that need no session. With Cloudflare Access as the login the version needs
its token, and only the two health probes answer without one:

| Endpoint | Meaning |
|---|---|
| `GET /healthz/live` | `200` while the process is up. It checks nothing else, so a database outage does not get a healthy process restarted. |
| `GET /healthz/ready` | `200` when the database answers a query (checked within 2 seconds), `503` with the problem `not_ready` otherwise. The reason is in the service log, not in the response: the service logs `not ready` (with the reason) once when it stops being ready and `ready again` once when it recovers. |
| `GET /api/v1/version` | JSON with `version`, `commit` and `built_at` of the running binary. |

`tonesmith version` prints the same three values for a binary or image without starting it.

The image has a `HEALTHCHECK`, so `docker ps` shows `healthy` or `unhealthy` and Compose can wait for it
(`depends_on` with `condition: service_healthy`). Because the image has no shell, the check is the binary itself:
`/tonesmith healthcheck` asks `/healthz/live` on `TONESMITH_LISTEN_ADDR` and exits 0 on a `200` and 1
otherwise, within 3 seconds. It loads the whole configuration like the service, so a configuration that the service
refuses makes it fail too (exit code 2). In Kubernetes use `/healthz/live` as the liveness probe and `/healthz/ready` as
the readiness probe.

## Metrics

Metrics are in the Prometheus text format at `GET /metrics` on the internal listener (`METRICS_ADDR`, for example
`:9090`), which is off until you set that address. The public port does not serve `/metrics`. The listener has no
authentication, so do not publish its port: expose it only to your monitoring system.

| Metric | Meaning |
|---|---|
| `http_requests_total` | Requests served, by route pattern, method and status. |
| `http_request_duration_seconds` | How long they took, by route pattern and method. |
| `jobs` | Background jobs in the queue now, by `kind` and `state`: `queued`, `running` or `failed` (to be retried, or given up; one given up is counted for 7 days). |
| `jobs_collection_errors_total` | Scrapes that could not read the jobs from the database. Such a scrape has no `jobs` series. |
| `auth_sign_in_total` | Sign-in attempts, by `method` (`password`; `code` for its second step, with a code of an authenticator app or a recovery code; `passkey`; or `oidc`, a sign-in or an invite through an identity provider) and `outcome`: `success`, `code_required` (the password is right and a code is needed, so nobody is signed in yet), `invalid_credentials`, `throttled`, `busy` (no turn to be checked, see `PASSWORD_CHECKS`), `refused` (not looked at: a code for which no sign-in was waiting, or a password or code while password sign-in is off) or `error` (not completed: a failure of the service, or the client hung up first; also an attempt that got no turn and could not be taken off the count of failures, which is logged as an error). A request that breaks the contract is no attempt. Of `passkey`, `invalid_credentials` is an answer of a device that was refused and `throttled` a sign-in that could not start because the address has too many in progress; a start is not counted otherwise. Of `oidc`, `invalid_credentials` is an answer of the provider that did not verify, `refused` a sign-in that was not allowed or a callback that matched none in progress, `provider_unavailable` a provider that could not be reached or used, and `throttled` a start over the limit; linking an identity is not counted ([Linked sign-in](AUTHENTICATION.md#linked-sign-in)). |

With Cloudflare Access as the login there are no sign-ins to count.

The collectors of the Go runtime and the process are there too. No label may name a user or anything a user wrote.

## Logs

`serve` and `migrate` write their log to stdout, one JSON object per line. `LOG_LEVEL` (`debug`, `info`, `warn` or
`error`; the default is `info`) sets the lowest level that is written.

The service writes no entry for each request: the metrics count them. A request has a correlation ID, and the entries
logged while it is served carry it as `correlation_id`. The response repeats it in the `X-Request-ID` header, and the
body of an error answer has it as `correlation_id`, so the entries behind an error a user saw can be found. A caller can
send its own `X-Request-ID` to trace a request across systems: a value of 1 to 64 characters from `A-Za-z0-9._-` is
used, and any other value is replaced by a generated one.

A request that fails because of the service is logged as an error, `operation failed`, with the failure in `error`. One
that the client gave up, by closing the connection, is logged at `debug` level only, because anybody can cause that
again and again.

An answer of a passkey that was refused is logged at `info` level, `passkey sign-in refused` or
`passkey addition refused`, with why in `error`; the user is told only that it was not accepted. The cause is one of
the service's own texts, such as `the answer was made on a page of another origin` (check `PUBLIC_URL`),
`the answer was made for another host name`, `the device did not verify the person` or
`no such open ceremony`. The entry quotes nothing of the answer: it holds neither the answer nor the
challenge, and no email address.

A failure of an identity provider is logged as `identity provider failed`, with its slug in `provider` and the kind of
failure in `error_class`, at most once a minute for each kind and provider
([When a provider fails](AUTHENTICATION.md#when-a-provider-fails)). The entry holds nothing of what the provider or the
browser sent.

The first time after a start that `X-Forwarded-For` arrives from a peer that is not a trusted proxy, the service logs a
warning, `ignoring X-Forwarded-For from a peer that is not a trusted proxy; ...`: a proxy may be missing in
[`TRUSTED_PROXIES`](CONFIGURATION.md#trusted-proxies), and then failed sign-ins are limited for all clients together.

With Cloudflare Access as the login, a refused request is logged without the address or the token:
`request without a valid token of Cloudflare Access refused`, with the `reason`, and
`request of a person who is not in the list of users refused`, each at most once a minute. When Cloudflare does not give
its keys, the entry is `fetching the keys of Cloudflare Access failed`; the service goes on with those it has for up to
a day.

Secrets and tokens are not logged. The value of an attribute whose name contains `password`, `token`, `secret`,
`cookie` or `authorization` is replaced by `[REDACTED]`.

### Background jobs

The service logs `background jobs started` and, on a stop, `background jobs stopped`
([which jobs there are](ARCHITECTURE.md#background-jobs)). A job has a correlation ID of its own, or that of the request
that enqueued it.

| Entry | Level | Meaning |
|---|---|---|
| `expired data removed` | `info` | A run of the cleanup succeeded, with the number of rows removed of each kind, such as `sessions_deleted`. |
| `reencryption enqueued` | `info` | A start found secrets under a key other than the primary one ([Encryption keys](ENCRYPTION-KEYS.md#rotating-a-key)). |
| `reencryption complete` | `info`, `warn` if `remaining` is not 0 | The secrets were moved: `primary_key_id`, `reencrypted`, `remaining`. |
| `secret left under its key` | `warn` | A secret could not be decrypted: `scope`, `setting_key`, `user_id`, `key_id`, `reason`. |
| `reencryption deferred` | `info` | The job is for another primary key and was put back: `job_primary_key_id`, `primary_key_id`, `waited`. |
| `reencryption cancelled` | `warn` | No instance with the job's primary key took it in 30 minutes: the same attributes. |
| `library read` | `info` | A library was read: `library_id`, `files` that are there now, and of this reading `new`, `changed`, `missing`, `returned`, `skipped` (could not be read), `facts_read` (tabs, tracks, PDFs and e-books that were read for what they say about themselves), `facts_unreadable` (damaged or locked) and `duration`. |
| `file added` | `info` | A user added a file to a song: `library_id` and `size` in bytes. |
| `adding a file failed` | `error` | A file could not be added to a song, or is in its folder without the song: `upload_id`, and the failure in `error`. Logged once, when it happens, with the correlation ID of the request that started the upload; the answers that tell the user have their own. |
| `unfinished files not removed` | `warn` | A reading could not delete what an interrupted adding left in the folder of `library_id`. The next one tries again. |
| `reader of a book crashed` | `warn` | A PDF or e-book made its reader crash, and goes by its name: `format`, such as `epub`, and `operation`, `metadata` or `cover`. |
| `library unreachable` | `warn` | The folder of `library_id` cannot be reached. Logged when it becomes so, not in each reading. |
| `library without tagged books` | `warn` | No book in the Calibre library `library_id` has its tag, so nothing was changed. Logged when it becomes so, not in each reading. |
| `background job failed` | `error` | An attempt returned an error: `job_kind`, `attempt`, `max_attempts`, `error`. |
| `background job panicked` | `error` | An attempt panicked: the same, with `panic` and `trace`. |
| `reading the background jobs for the metrics failed` | `warn` | A scrape could not read the jobs. |

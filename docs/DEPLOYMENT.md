# Deployment

How to run an instance of ToneSmith: what it needs, how to start, back up, stop and upgrade it.

## What you need

- A container image of ToneSmith: a published release, or one you build with `task build:image`
  (tag `tonesmith:local`). Releases are published as `ghcr.io/toshik1978/tonesmith:<version>`,
  for `linux/amd64` and `linux/arm64`, where `<version>` is the release without the leading `v`,
  for example `1.2.3`. Every release that is not a prerelease moves the tag `latest` to itself, in
  the order the releases are published, so name a version in production. An image released from the public
  repository carries a build provenance attestation, which you can check with
  `gh attestation verify oci://ghcr.io/toshik1978/tonesmith:<version> --owner toshik1978`. The
  notes of each release are on its GitHub release page and in `CHANGELOG.md`.
- PostgreSQL 17 or newer, with a database and a role that owns it. ToneSmith creates its own tables and applies its
  own schema changes; it needs no superuser rights and no extension. It refuses to start on an older server.
- A public HTTPS URL for the instance, normally a reverse proxy that terminates TLS in front of
  port 8080 and passes on the host the browser asked for ([Reverse proxy](#reverse-proxy)).
- Settings, supplied as environment variables or files (see [Configuration](CONFIGURATION.md)).

The image holds one static binary, `/tonesmith`, on a distroless base: no shell and no package
manager. It runs as the non-root user `65532` and listens on 8080, and for metrics on
the address `TONESMITH_METRICS_ADDR` when you set one. Its entrypoint is `/tonesmith` and the default command is
`serve`, so `docker run <image>` starts the service, and any other command is given as the arguments. The image has a
`HEALTHCHECK` (see [Observability](OBSERVABILITY.md#health)), so `docker ps` reports the container as `healthy`
once the service is up. The licences of everything in it are in `/licenses`
(`docker cp <container>:/licenses .`).

> `compose.dev.yaml` is a PostgreSQL for local development and tests only. Its settings (`fsync=off`,
> `full_page_writes=off`, public credentials) trade safety for speed. Do not deploy it.

## Install on one machine

ToneSmith and PostgreSQL with Docker Compose. Run the commands as root, in one shell, and replace
`tonesmith.example.com` and `admin@example.com` with your own host and address.

### Write the secrets

Each secret is a file that only the user of its container can read: `65532` for ToneSmith, `70` for PostgreSQL in the
image used here.

```bash
umask 077
mkdir -p /opt/tonesmith/secrets
cd /opt/tonesmith
chmod 0755 . secrets
DB_PASSWORD="$(openssl rand -hex 32)"
openssl rand -hex 32 >secrets/postgres_password
printf 'postgres://tonesmith:%s@postgres:5432/tonesmith?sslmode=disable\n' "$DB_PASSWORD" >secrets/database_url
printf 'k1:%s\n' "$(openssl rand -base64 32)" >secrets/encryption_keys
chown 70 secrets/postgres_password
chown 65532 secrets/database_url secrets/encryption_keys
chmod 0400 secrets/*
```

`sslmode=disable` is right here because the connection never leaves the private network of the containers. For a server
on another machine use `sslmode=verify-full`, or at least `require`.

### Write the Compose file

Save this as `/opt/tonesmith/compose.yaml`:

```yaml
name: tonesmith

services:
  tonesmith:
    image: ghcr.io/toshik1978/tonesmith:0.1.0 # the newest release
    restart: unless-stopped
    depends_on:
      postgres:
        condition: service_healthy
    environment:
      TONESMITH_PUBLIC_URL: https://tonesmith.example.com
      TONESMITH_DATABASE_URL_FILE: /run/secrets/database_url
      TONESMITH_ENCRYPTION_KEYS_FILE: /run/secrets/encryption_keys
      TONESMITH_ADMIN_EMAILS: admin@example.com
      TONESMITH_TRUSTED_PROXIES: 10.80.80.1/32 # the gateway of the network web, below
      # TONESMITH_LIBRARY_ROOTS: /library # see Folders for the Library
    volumes:
      - ./secrets/database_url:/run/secrets/database_url:ro
      - ./secrets/encryption_keys:/run/secrets/encryption_keys:ro
      # - /srv/music:/library:ro # see Folders for the Library
    ports:
      - "127.0.0.1:8080:8080"
    networks: [web, internal]
    stop_grace_period: 40s

  postgres:
    image: postgres:19-alpine
    restart: unless-stopped
    environment:
      POSTGRES_PASSWORD_FILE: /run/secrets/postgres_password
    volumes:
      - ./secrets/postgres_password:/run/secrets/postgres_password:ro
      - postgres-data:/var/lib/postgresql
    networks: [internal]
    healthcheck:
      test: ["CMD", "pg_isready", "--username=postgres", "--host=127.0.0.1"]
      interval: 5s
      timeout: 3s
      retries: 30

networks:
  # A proxy on this machine reaches the service from the gateway, so its address is fixed.
  web:
    ipam:
      config:
        - subnet: 10.80.80.0/24
          gateway: 10.80.80.1
  # No way out and no published port: only the containers of this file reach each other here.
  internal:
    internal: true

volumes:
  postgres-data:
```

Port 8080 is published on `127.0.0.1` alone, so only programs on this machine reach it. They all arrive from the gateway
of the network `web`, which is why that address is the [trusted proxy](CONFIGURATION.md#trusted-proxies): without it all
visitors would count as one client, and one stranger's wrong passwords could block the sign-in of everybody. If the
subnet is taken on your machine, choose another and change all three addresses.

### Create the database

Start PostgreSQL alone, then create the role and its database as the superuser:

```bash
docker compose up --detach --wait postgres
docker compose exec -T postgres psql --username=postgres --set=ON_ERROR_STOP=1 <<SQL
CREATE ROLE tonesmith LOGIN PASSWORD '$DB_PASSWORD';
CREATE DATABASE tonesmith OWNER tonesmith ENCODING 'UTF8' TEMPLATE template0;
SQL
unset DB_PASSWORD
```

On a server that you already run, run the same two statements in `psql` as a superuser, with a password of your own, and
put the address of that server into `secrets/database_url`. A password with characters such as `@`, `/` or `%` must be
percent-encoded in the URL. ToneSmith creates its tables on the first start.

### Start

```bash
docker compose up --detach --wait
curl --fail --silent --show-error http://127.0.0.1:8080/healthz/ready && echo ready
```

Point your [reverse proxy](#reverse-proxy) at `127.0.0.1:8080`. For [Caddy](https://caddyserver.com), which also gets the
certificate, this is the whole site in the `Caddyfile`:

```text
tonesmith.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

When something does not start, `docker compose logs tonesmith` says why; see [Troubleshooting](TROUBLESHOOTING.md).

### The first administrator

With [Cloudflare Access as the login](AUTHENTICATION.md#cloudflare-access-as-the-login) skip this section: the account
of an administrator is created with their first visit.

A new instance has no accounts. The way to the first one is a one-time setup link for an address listed in
`ADMIN_EMAILS`, which the operator prints on the command line:

```bash
docker compose exec tonesmith /tonesmith admin setup-link --email admin@example.com
```

The command is a plain subcommand of the binary, so it works in the image without a shell (`docker exec` and
`kubectl exec` run it the same way). It uses the configuration of the container, works while the service runs and applies
no migrations. The link is the only thing it writes to stdout; the log, on stderr, names the link by its ID and expiry,
never by its address.

Open the link in a browser. The page names the address and asks for a display name and a password of 12 to 256
characters that is not one of the most common ones. **Create account** makes the account and signs you in. Later you
sign in with the address and the password at `/sign-in`, where ToneSmith leads anybody who is not signed in; **Sign out**
is in the menu under your name ([Authentication](AUTHENTICATION.md)). A browser that is signed in already cannot use a
link: sign out first, or open it in one that is not, such as a private window.

The part of the link after `#` is its secret. The browser does not send it to a server, so it is in no access log, and
the page takes it out of the address bar as soon as it has read it. To open the page again, open the whole link again.

The link is a credential. It is valid for 24 hours, printing another one for the same address revokes it, and it stops
working when the address leaves `ADMIN_EMAILS`. The command exits 2 when the address is not listed there, and 1 when an
account with that address exists or the database or its schema is not usable.

### Other people

There is no open sign-up. Sign in as an administrator and open **Settings**, **Users** in the account menu: invite a
person by their address, copy the link, which is shown only once, and pass it on; ToneSmith sends no email. There you also
give a new password with a reset link, end sessions, and disable or delete accounts
([Managing accounts](AUTHENTICATION.md#managing-accounts)).

### Folders for the Library

ToneSmith shows the tabs, books and tracks that lie in folders of your server ([Library](LIBRARY.md)). To open a folder
to it, uncomment the two lines in `compose.yaml`: the mount, with your folder in place of `/srv/music`, and
`TONESMITH_LIBRARY_ROOTS`, which names the folder as the container sees it. Then run
`docker compose up --detach --wait`, and connect the folder, or folders below it, under **Settings**, **Libraries**.

- **Mount it read-only**, with `:ro`. ToneSmith never changes your files, and the mount makes sure of it. Only a folder
  [to which files are added](#folders-to-which-files-are-added) needs more.
- **The user `65532` must be able to read it**: the files need the right to read, the folders also the right to enter
  (`r-x`), for that user, for one of its groups or for everybody. What it cannot read is counted under **Could not be
  read** on the page **Libraries**.
- **When only a group may read the files**, give the container that group instead of opening the files to everybody.
  `stat -c %g /srv/music` prints its number; add it to the service `tonesmith`:

  ```yaml
      group_add: ["1000"] # the number that stat printed
  ```

- **Mount a separate disk on the host before the container starts.** Otherwise the container sees the empty folder
  below it, and the library is "Not reachable". Mount the disk and run `docker compose restart tonesmith`.
- **Give several instances the same folders under the same paths.** They share one database, so an instance without a
  folder cannot open its files, and a reading that it does reports the library as "Not reachable".

In Kubernetes, mount the volume with `readOnly: true` and put the number of the group into `supplementalGroups` of the
pod's `securityContext`. Set `readOnly: true` on the `persistentVolumeClaim` of the pod's `volumes` as well: with the
`fsGroup` that the [secrets](#secrets-from-files) need, Kubernetes may otherwise change the group and the rights of the
files.

#### Folders to which files are added

An administrator can let a user [add files to songs](SONGS.md#add-a-file) in the app. ToneSmith then makes new files and
folders in the folder of that user, below `Songs` or a folder that the user [sorts as
songs](LIBRARY.md#a-folder-with-songs), and changes nothing that is there. It needs three things for that:

- **A mount to write to.** Keep the others read-only, and mount the folder of the user once more without `:ro`:

  ```yaml
      volumes:
        - /srv/music:/library:ro
        - /srv/music/anna:/library/anna # files may be added here
  ```

  In Kubernetes leave out `readOnly: true` for it, on the volume, too. Then `fsGroup` can change the group and the
  rights of all files there, as said above. Give `fsGroup` the number of the group that the files have already, in place
  of `65532`: it serves the secrets as well. That keeps the group, but Kubernetes can still give it the right to write to
  all files there.
- **The right to write** for the user `65532`, in the folder itself, in `Songs`, in each folder that the user sorts as
  songs, and in the folders below these. When a group gives it the right, as above, let the folders pass their group on:

  ```bash
  chgrp -R 1000 /srv/music/anna
  find /srv/music/anna -type d -exec chmod g+rwxs {} +
  ```

  What ToneSmith makes belongs to the user `65532` and gets the rights of the folder that it lies in, a file without the
  right to execute. So whoever may change that folder by its group may change the new file as well.
- **A file system with hard links**, such as ext4, XFS or Btrfs. FAT and exFAT, which many USB sticks have, know none.
  Folders on several disks and mounts are no problem, as each file is written and named within one folder.

Then **Allow adding files** under **Settings**, **Libraries** tries to make a file at the top of the folder, and says so
when that fails. It does not try the folders below: when a file is refused later, check the rights of these.

While a file comes in, it is called `.tonesmith-<id>.part`. Tell programs that sync or back up the folder to skip
`.tonesmith-*`. A reverse proxy must let [requests of 20 MB](#reverse-proxy) through.

### A forgotten password

An administrator issues, under **Settings**, **Users**, or the operator prints, a one-time link with which the holder of an account sets a new
password. The operator's command is:

```bash
docker compose exec tonesmith /tonesmith admin reset-link --email admin@example.com
```

It works for any account, and like `setup-link` it runs while the service runs, applies no migrations and writes the
link, and only the link, to stdout. Hand the link to the person whose account it is: whoever opens it chooses the
password of that account. Completing it ends every session of the account and signs that browser in; an account with an
authenticator app is asked for a code first ([Authenticator app](AUTHENTICATION.md#authenticator-app)). A browser that
is signed in already cannot use the link: sign out first, or open it in one that is not.

The link is a credential like the setup link. It works once, for `RESET_LINK_TTL`
([Settings](CONFIGURATION.md#settings), 24 hours by default), and printing another one for the account revokes it. A
disabled account gets a link too, which works only once the account is enabled. The command exits 2 when `--email` is
missing or a setting is wrong, and 1 when no account has that address or the database or its schema is not usable.

### Back up

The database holds everything but the files of the [Library](#folders-for-the-library), which stay in your folders: back
those up yourself. Write a dump under another name until it is complete, so that one that broke off is never taken for a
good one:

```bash
cd /opt/tonesmith
docker compose exec -T postgres pg_dump --username=postgres --format=custom tonesmith >tonesmith.dump.part
mv tonesmith.dump.part tonesmith.dump
```

Run it every day, and keep copies on another machine, where only you can read them. The dump does not hold the
encryption keys: keep a copy of `secrets/encryption_keys` as well ([Encryption keys](ENCRYPTION-KEYS.md)).

### Restore a backup

This **replaces** the database with the backup. ToneSmith is stopped meanwhile. Try it once before you need it.

```bash
cd /opt/tonesmith
docker compose stop tonesmith
docker compose exec -T postgres psql --username=postgres --set=ON_ERROR_STOP=1 <<'SQL'
DROP DATABASE tonesmith WITH (FORCE);
CREATE DATABASE tonesmith OWNER tonesmith ENCODING 'UTF8' TEMPLATE template0;
SQL
docker compose exec -T postgres pg_restore --username=postgres --dbname=tonesmith --exit-on-error <tonesmith.dump
docker compose up --detach --wait
```

## Running it in detail

On start, the service does the following, in this order, and logs its progress as JSON on stdout:

1. Validates the configuration (exit code 2 on any problem).
2. Connects to the database and applies pending schema migrations.
3. Checks the encryption keys against the database, and stops (exit code 1) on a wrong or a missing one
   ([TROUBLESHOOTING](TROUBLESHOOTING.md#exit-code-1-an-encryption-key)).
4. Starts the background jobs, which remove expired data and, after a new primary key, encrypt the stored secrets
   under it ([Background jobs](ARCHITECTURE.md#background-jobs), [Encryption keys](ENCRYPTION-KEYS.md#rotating-a-key)).
5. Starts the metrics listener when `METRICS_ADDR` is set.
6. Opens the public listener, so readiness can never pass before the schema is current.

Several instances may start at once against one database: they take turns under a PostgreSQL
advisory lock, each migration is applied exactly once, and a waiting instance retries for up to
five minutes. Migrations use up to two connections of their own, in addition to `DB_MAX_CONNS`, and the background jobs
keep one more for as long as the service runs.

### Secrets from files

The encryption keys are a secret, and the database address holds a password, so use `TONESMITH_ENCRYPTION_KEYS_FILE`
and `TONESMITH_DATABASE_URL_FILE` instead of putting them on a command line.
The service runs as the user `65532`, so it can read a secret file only when that user owns it or the mode lets that
user in. Otherwise the start fails with exit code 2 and
`TONESMITH_DATABASE_URL_FILE: cannot read the file: permission denied`. With a bind mount, give the file on the host to
that user (`chown 65532`) and keep it private (`chmod 0400`). In Kubernetes, mount the secret as a volume with
`defaultMode: 0400` and run the pod with `runAsUser: 65532` and `fsGroup: 65532`.

### Reverse proxy

The service answers only requests for the host of `PUBLIC_URL`, and its port when the URL names one; any other `Host`
gets `421` with the code `misdirected_request` and the log entry `request for another host refused`
([SECURITY](SECURITY.md#cross-site-requests) says why). The reverse proxy must therefore pass on the `Host` the browser
sent, not put the address of the container in its place:

- Caddy passes it on unless told otherwise.
- nginx puts the address of `proxy_pass` in its place; add `proxy_set_header Host $host;`, or
  `proxy_set_header Host $http_host;` when `PUBLIC_URL` names a port.

The health probes under `/healthz/` are answered at any host, so an orchestrator can ask the listener at its own
address. The proxy must also pass `Origin` and `Sec-Fetch-Site` on as the browser sent them.

Where [adding files](SONGS.md#add-a-file) is allowed, the proxy must let request bodies of 20 MB through. A larger file
is sent in parts of that size, so no request is larger. A smaller limit of the proxy refuses files before they reach
the service:

- Caddy has no limit unless told otherwise.
- nginx takes 1 MB; add `client_max_body_size 20m;`.

With several instances behind a balancer, a client must stay with one of them (sticky sessions): only the instance where
adding a file began knows how much of it is there. One instance needs nothing.

List the address of the proxy in `TRUSTED_PROXIES` ([Trusted proxies](CONFIGURATION.md#trusted-proxies)): the service
then takes the client's address from `X-Forwarded-For`. Sessions and security events record that address, and failed
sign-ins are limited by it: without the entry every client counts as the proxy, so that the failures of all of them add
up and can block the sign-in of everybody. Behind a Cloudflare Tunnel read [Cloudflare Tunnel](#cloudflare-tunnel).

The proxy must set that header itself, by appending the address it received the request from or by overwriting the header
with it. Otherwise every client can choose its address, and the service cannot detect it:

- Caddy does this by default: its `reverse_proxy` replaces the header a client sent with the client's address, and appends
  only to one from a proxy that Caddy itself is told to trust.
- nginx passes a client's own header on unchanged; add `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;`.

### Cloudflare Tunnel

`cloudflared` runs next to the service, takes the requests that Cloudflare receives for your hostname and sends them to
the service over a connection that it opens itself. Nothing needs to listen on the Internet. The settings below make the
service and Cloudflare agree on who the client is, which host is asked for and who sends which header.

- **`PUBLIC_URL` is the hostname of the tunnel, exactly**, such as `https://tonesmith.example.com`. The tunnel passes on
  the `Host` of that hostname unless `originRequest.httpHostHeader` is set; leave that unset, or set it to the host of
  `PUBLIC_URL`. This was not tested against a running tunnel: when every request but the health probes is answered with
  `misdirected_request`, the tunnel puts another host in, and the log entry names it.
- **`TRUSTED_PROXIES` lists the address of `cloudflared` and nothing else.** Give `cloudflared` a fixed address, for
  example `ipv4_address` in a compose network of your own, and list it as `/32`, or list the small subnet that only your
  tunnels use. Never list the ranges of Cloudflare: `cloudflared` is the peer of the service, not Cloudflare, and a
  Cloudflare Worker (anyone's, on any account) can send a request with an `X-Forwarded-For` of its choice from those
  ranges. Cloudflare puts the address of the real client in `X-Forwarded-For`, which the service then reads from the one
  trusted peer ([Trusted proxies](CONFIGURATION.md#trusted-proxies)).
- **Do not publish port 8080 on the host.** Docker's `docker-proxy` relays every connection to a published port from the
  gateway address of the container's network. If that address is trusted (because `cloudflared` runs on the host and
  reaches the port through it), so is everybody else who can reach the port, and any of them can name an address of
  their choice in `X-Forwarded-For`. Put the service and `cloudflared` on one network, let `cloudflared` reach
  `http://tonesmith:8080` there, and publish nothing.
- **Turn off what rewrites pages**, because the Content-Security-Policy of the service (no inline script, scripts from
  the instance only) blocks what they add and the app then fails or logs violations: Rocket Loader, Email Address
  Obfuscation, the automatic setup of Web Analytics (the beacon) and Zaraz.
- **Cache nothing under `/api/` and `/auth/`.** The service marks those answers `Cache-Control: no-store`, and the files
  of a library `private, no-cache`; Cloudflare honours both by default. Do not add a Cache Rule (for example "Cache
  Everything") that reaches them, because an answer cached there is one user's data handed to another. The files of the
  web app under `/assets/` are fine to cache.
- **Consider blocking `/healthz/*` and `/api/v1/version` at the edge** (a WAF custom rule that blocks those paths for
  every request that is not yours). The health probes answer without a session and at any host. The version needs no
  session either, unless Cloudflare Access is the login, and names the build of the service. The probes of a container
  runtime reach the service at its own address and do not pass the edge.
- **HSTS has one source.** The service sends `Strict-Transport-Security` (`max-age=31536000`) by default. The same
  setting of Cloudflare (SSL/TLS, Edge Certificates, HTTP Strict Transport Security) replaces the header of the service
  with its own values, so two places decide, and the one that wins is the one you may not remember. Choose: keep
  `TONESMITH_HSTS` at its default and leave Cloudflare's off, or set `TONESMITH_HSTS=false` and configure it at
  Cloudflare. Turning it on is hard to undo, because a browser keeps the policy for the whole `max-age`: check that
  every subdomain of the hostname answers over HTTPS first.
- **Access can be the login.** Cloudflare Access in front of the tunnel is a second login before the one of ToneSmith,
  unless you let it replace that: [Cloudflare Access as the login](AUTHENTICATION.md#cloudflare-access-as-the-login).

### Migrations as a separate step

`serve` applies pending migrations itself, so a separate step is never required. `tonesmith migrate` takes the same
configuration, applies pending migrations and exits. Two cases call for it:

- The database role of the service may not change the schema. Run `tonesmith migrate` with a role that may, then start
  the service with a role that can only read and write the data: `SELECT`, `INSERT`, `UPDATE` and `DELETE` on the
  tables, `USAGE` on their schema and on the sequences, also on those that later migrations add. When a migration is
  pending, a service started that way stops with exit code 1 and a `permission denied` from the database.
- A rollout must stop before the first new instance starts. Run `tonesmith migrate` as a step of the rollout and go on
  only when it exits with code 0.

### Help

`tonesmith help` lists the commands, and `tonesmith help <command>` (or `--help` after a command)
describes one. Help reads no settings and prints to stdout. Without a command, `tonesmith` runs `serve`.

### Exit codes

Every command exits 0 on success, 1 on a runtime failure and 2 on a usage or configuration
error; a usage error (an unknown command or flag, an extra argument) prints the reason and the usage
to stderr. For `serve`, 1 means the service could not start (for example the database is unreachable),
failed while running, or had to be stopped by force.

### Stopping

On `SIGTERM` or `SIGINT` the service stops accepting connections, lets running requests and background jobs finish, and
exits within `SHUTDOWN_TIMEOUT`. The exception is a request that brings a part of a file for a song: it is ended, the
unfinished file is removed, and the user has to add the file again. Jobs that are about to overrun it are cancelled and
run again later. Whatever is still running at that point is abandoned. Give the container runtime a stop grace period
longer than the timeout (Compose `stop_grace_period`, Kubernetes `terminationGracePeriodSeconds`).

## Upgrades

1. Back up the database ([Back up](#back-up)). Migrations change the schema in place.
2. Pull the new image and restart the container. With Compose, change the version in
   `compose.yaml`, then `docker compose pull tonesmith` and `docker compose up --detach --wait`.
3. Check `/healthz/ready` and the log: the service logs each `migration applied`, or
   `database schema is up to date`.

During a rolling update, instances of the old version keep running against the migrated schema until they are replaced;
to avoid that, stop all instances before you start the new version. A migration that fails stops the start with
exit code 1; fix the cause and start again.

There are no downgrades. The service only moves the schema forward, and an older image refuses a schema that a newer
version has migrated: `serve` and `migrate` stop with exit code 1, change nothing and name the last migration of the
database and the last one that they know. To return to an earlier version, restore the backup taken before the upgrade,
then start the earlier image.

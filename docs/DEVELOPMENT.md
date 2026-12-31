# Development

How the development environment and the tests work, and what to edit for the changes that are not obvious. What you
need installed, the list of commands, the commit conventions and the test-first rule are in
[CONTRIBUTING.md](../CONTRIBUTING.md); how the service is built is in [Architecture](ARCHITECTURE.md).

## The development environment

`task dev` starts three things and stops two of them when you press Ctrl-C:

- **The database.** PostgreSQL in Docker (`compose.dev.yaml`), published on `127.0.0.1:5434` (`TONESMITH_DB_PORT`
  changes the port). Its data lives in a Docker volume, so it survives a restart of the computer and `task db:down`. The
  database keeps running when `task dev` ends. It is tuned for the tests (`fsync` is off), so it is for development
  only.
- **The service.** `scripts/dev-server.sh` builds it into a temporary directory, never into `bin/`, which the
  end-to-end tests use, and runs it. Once a second it looks for a changed file under `cmd/` and `internal/` (tests
  excluded), `go.mod` or `go.sum`. After a change it builds again; when that works it stops the running service with
  `SIGTERM` and starts the new one, and when it fails it prints the compiler output and leaves the running service
  alone until the next change. It needs nothing but bash and the Go toolchain.
- **The web app.** The Vite development server at <http://localhost:5183> with live reload. Vite serves the web app in
  development; changes under `web/` reach the browser through it, not through the script above.

Open the address on port 5183, not the one of the service. There is one origin because Vite passes the
paths that belong to the service (`/api` and `/healthz`, listed in `web/vite.config.ts`) on to it, and the
service is told that its public address is the Vite one (`TONESMITH_PUBLIC_URL` in `.env`). So the requests the app sends are from the origin
that the service accepts (see [Cross-site requests](SECURITY.md#cross-site-requests)). Vite passes on the host the
browser asked for, and the service answers only the host of its public address, so open exactly
<http://localhost:5183>: at <http://127.0.0.1:5183> the page loads, but every request to the service is answered with
`421 misdirected_request`. The ports are variables of the Taskfile: `task dev DEV_WEB_PORT=5184` and `DEV_API_ADDR`
move them. Move the same values in `.env`, see below.

### The settings of the development service

The service runs on your machine, not in Docker, and gets its settings from `.env` in the repository root.

- `task setup` creates `.env` from `.env.example` when there is none. Nothing overwrites an existing one, not
  `task setup` or `task dev`. The file is yours to change, for example to set
  `TONESMITH_LOG_LEVEL=debug`, and it is not committed.
- Only the `tonesmith` command reads it, from the directory it starts in. So `task dev`, `go run ./cmd/tonesmith
  serve` and a debugger started in the repository root all see it. The tests and `task test:e2e` do not: the
  end-to-end script starts the service in a scratch directory, so your `.env` cannot change a run. The rules of the
  file, such as a variable of the process winning over it, are in [Configuration](CONFIGURATION.md#the-optional-env-file).
- `.env.example` sets what a development service needs: `TONESMITH_DEV=true` (which allows the `http://` public
  address), the database address, the public address (the Vite origin), a made-up encryption key, the administrator
  `admin@example.com` and the two listen addresses. A `.env` of your own that lacks the key or the administrator stops
  the start: copy the two lines from `.env.example`. Its comments say which of them must stay in step: the port of the
  database URL with `TONESMITH_DB_PORT`, the public address with `DEV_WEB_PORT`, and the listen address with
  `DEV_API_ADDR`.

### The setup link of the administrator

A new development database has no account. This prints the one-time setup link of the first administrator, and nothing
else, to stdout:

```sh
task dev:setup-link EMAIL=admin@example.com
```

`EMAIL` defaults to `admin@example.com`, and the address must be one of `TONESMITH_ADMIN_EMAILS` in `.env`. The command
applies no migrations, so the service must have started on the database once (`task dev`); before that it says
`the database schema is not current`. Open the link in a browser, choose a display name and a password, and you are
signed in. What the page asks and the rules of the link are in
[The first administrator](DEPLOYMENT.md#the-first-administrator).

### Starting the database from nothing

`task db:reset` stops the development database and deletes its volume: everything you stored, and the databases the
tests created on that server. The next `task dev` creates the schema again. `task db:down` keeps the data, and
`task clean:all` also deletes `web/node_modules` and the local image, so it is not the way to reset a database.

## Tests

| Kind | Command | What it needs |
|---|---|---|
| Go, against PostgreSQL | `task test` runs it together with the web and script tests. Alone: `task db:up`, set `TONESMITH_TEST_DATABASE_URL` to the URL it prints, then `go test -race ./...` | Docker for the development database, or a server of your own with a role that may create databases. The race detector needs a C compiler. Without the variable the database tests are skipped, with a message that says so, not failed. |
| Web unit tests | `task web:test` | The web dependencies (`task web:install`). The tests (`src/**/*.test.ts`, next to the code) run in jsdom, with an API client that answers from a table, so no browser and no service are needed |
| Script tests | `task test:scripts` | bash, go-task, git-cliff and jq, which mise installs. They run `scripts/test-*.sh` and `scripts/*_test.sh`, including `scripts/test-workflow-permissions.sh`, which fails when a workflow gets a permission it should not have, and `scripts/test-docs.sh`, which checks the links, anchors, task names and tool versions of the documents (not what they say of the code, which review holds to it) |
| End-to-end tests | `task test:e2e` | Docker for the database, and Chromium, which the task installs. It builds the service first |

No test judges how long something took on the machine it runs on: CI has two cores, and a limit that fits them says
nothing. What a specification promises about speed is held by what makes it fast, such as the index a query uses.

`task check` runs the first three, the scan of the history for secrets (`task lint:secrets`) and the web build. CI
runs on every pull request and every push to `main`, in parallel jobs that each show up on their own: the commit
messages (`task lint:commits`), the secrets, the lint (with the script tests and the check of the dependencies for known
vulnerabilities, `task audit`), the Go tests (once, with the race detector and coverage: `task cover`), the web tests
(`task web:cover`), the coverage floors on the reports of those two (`task cover:floors`) and the end-to-end tests
(`task test:e2e`, whose build is also the web build of `task check`). `scripts/test-require-ci.sh` fails when CI leaves
out a step of `task check`. When only documents changed since the last commit of `main` that passed CI, the Go, web and
end-to-end tests are skipped, with the coverage, the badges and SonarQube, which need them; `scripts/ci-scope.sh` says
what counts as a document. The run still succeeds, so such a commit can be released. After a push to `main`, CI also writes the numbers of the README badges (tests and
coverage, Go and web) to a gist with `schneegans/dynamic-badges-action`; it needs the repository secrets `GIST_ID` and
`GIST_SECRET_TOKEN`, and skips the step when they are not set (see [Releasing](RELEASING.md)). After a push to `main`,
CI also analyses the code on SonarQube (see [SonarQube](#sonarqube)). The caches of the Go build, the modules,
golangci-lint and npm are saved by the pushes to `main` and restored by every run.

### SonarQube

The code is analysed on a self-hosted SonarQube instance, in one project with the key and name `ToneSmith`
(`sonar-project.properties`). SonarQube imports what the checks produce, the golangci-lint findings of `.golangci.yml`
(`coverage/golangci-lint.xml`, written by `task lint`), the Go coverage and test results of `task cover`
(`coverage/go.out`, `coverage/go-tests.json`) and the web coverage of `task web:cover` (`web/coverage/lcov.info`), and
runs its own rules on the Go code and the web app beside them. The generated code, the test data and the vendored job
queue schema are left out. The quality gate is the instance's default, Sonar way, on the new code since
the last release tag, and it blocks: the analysis fails when the gate is red.

- In CI, the `sonar` job runs `task sonar:scan` after a push to `main`, with the reports of the lint, Go and web jobs. It reads the
  address of the instance and an analysis token from the repository secrets `SONAR_HOST_URL` and `SONAR_TOKEN`, and
  fails without them. Only `main` is analysed: no other branch and no pull request.
- On your machine, `task sonar` produces the reports (the Go tests need the database, as in `task test`) and runs the
  same analysis. Export `SONAR_HOST_URL` and `SONAR_TOKEN` first; `.env` holds the settings of the service and the task
  does not read it. A local run reports to the same project as CI and replaces the last analysis of `main` there until
  the next push.
- A push to `main` runs `task sonar` first (`scripts/sonar-before-push.sh`, a hook of `.pre-commit-config.yaml`) and is
  refused when the quality gate is red, so that a finding does not cost a run of CI.

A finding is fixed in the code. Where a rule is wrong for this project, `sonar-project.properties` leaves it out with
`sonar.issue.ignore.multicriteria` and a comment that says why; nobody marks an issue on the server.

### The image build runs no tests

The `Dockerfile` builds: the `web` stage installs the web dependencies and builds the web app, the `build` stage compiles
the binary with the web build embedded, and the final stage holds the binary on a distroless base. It runs no test and
no check that the generated code is current, and it copies only what the build reads (`web/`, `cmd/`, `internal/`,
`go.mod` and `go.sum`), with `LICENSE` and `NOTICE`. The `build` stage also collects the licences of the Go modules and
of the web app for `/licenses` in the image, so no list of them is committed. CI ran `task check` and `task test:e2e` on the commit that is tagged, and the release workflow
smoke-tests the image it builds (`task smoke:image` does the same for `task build:image`; see
[Releasing](RELEASING.md)). So a test may read any file of the checkout, and a comparison of the code with a document or a
contract needs no home in the `Dockerfile`.

### Test doubles

The double follows from what a test covers. A call or a request that has no answer fails the test.

- **A package** mocks the interfaces it owns, with the mocks of `task generate:mocks`
  ([adding one](#changing-the-api-a-migration-or-a-query)).
- **An adapter** of an external service answers from JSON files in its `testdata/` through an HTTP transport of the test,
  so it needs no socket and no network. Save an answer there as the real service writes it, with made-up data.
- **The database** is never a double: the tests use a real PostgreSQL through `internal/testutil`.
- **An OpenID Connect provider** is the exception to the second rule: the tests run one inside the test process,
  `internal/testutil/fakeoidc`. A provider binds each code to the code challenge of one request and signs its nonce
  and an expiry into the ID token, and the check of exactly that is what has to be tested: a recorded answer cannot
  carry the nonce of a new request, and a mock of the interface would leave the adapter untested. It listens on
  loopback only, makes its own keys, and misbehaves when a test tells it to. The
  [end-to-end tests](#end-to-end-tests), where the service is a process of its own, run the same provider as a program.
- **Cloudflare Access** is the second exception, for the same reason: `internal/testutil/fakeaccess` is a team that signs
  tokens for any person and time, with keys that a test can replace, and hands the keys to the verifier through its
  transport, without a socket.

A double written by hand needs a reason that a mock or a recorded answer does not meet: `clock.FakeClock` and
`clock.FakeRandom` move only as the test says, and a body, a writer or a `testing.TB` that must fail does so on demand.

### End-to-end tests

`scripts/e2e.sh` starts the built service (`bin/tonesmith`, which embeds the web app) and runs the Playwright tests in
`web/e2e` against it in Chromium. It creates a database of its own on the development server, named
`tonesmith_e2e_` and a number, and drops it at exit, so your development data stays as it is. The service listens on a
free port in development mode, and its settings are in the environment of the script, not in `.env`.
The service has three made-up administrators (`web/e2e/signUp.ts` says what each is for). `web/e2e/global-setup.ts`
makes the account of one once, with a setup link, and a spec of pages that need a signed-in user starts its browser with
that session. `web/e2e/accounts.spec.ts` sets up another in the browser, then signs out and in, and with the session of
the run invites a person and does to their account what an administrator can. It invites one more, who changes their
password, signs out everywhere, downloads their data and deletes their account. `web/e2e/security.spec.ts` invites a
person of its own, who sets up an authenticator app, signs in with its codes, which the spec computes from the key, and
has it removed. A second person of the same spec signs in with a passkey of the browser's virtual authenticator, which
the spec adds to their tab over the Chrome DevTools Protocol, and lives without a password until a reset link.

`web/e2e/providers.spec.ts` goes through the pages of identity providers and of the password sign-in switch: adding a
provider, linking, signing in, unlinking, an identity that is linked to nobody, joining by invite, failures at the
provider, turning password sign-in off with its refusals, signing in with a passkey and through the provider meanwhile,
and turning it on again from the page and with the operator command. The script builds and runs the provider
(`internal/testutil/fakeoidc/provider`) next to the service, on loopback, with a certificate made for the run that only
the service is told to trust (`SSL_CERT_FILE`); the spec tells it who signs in next over a control address of its own.
It is for tests only: the image build context leaves `internal/testutil` out, and no build target compiles it into a
release. Also after a failure, the spec leaves the instance with password sign-in on and no provider, as the specs after
it expect.

`web/e2e/library.spec.ts` connects a folder, searches it, finds its songs on the start page, gets from there to a tab
and a track, opens an entry, plays, opens and downloads files, sorts and corrects by hand, takes files and the folder
away, shares the folder, connects a Calibre library, and joins an e-book with its discs in another library. It also
checks that the service changes nothing in the folders: a test that changes a file on the disk does it with `onDisk`,
which compares everything there with what the last such change left. The script opens an empty folder of its scratch
directory to the service (`TONESMITH_LIBRARY_ROOTS`), and the spec fills it with made-up files. It disconnects the
folder afterwards, so that the specs after it find the Library empty.

`web/e2e/songs.spec.ts` connects a folder for a user of its own, whom the administrator allows to add files. The user
adds them on the page of a song and on the start page, attaches, detaches, corrects and deletes, and all of it is there
after a reading and after a folder was renamed. The administrator, who is another user, sees none of these songs. After
each step the spec compares the folder with what was there before: every old file is the same, and nothing is new but the
added files and their folders. How a song is found, opened and played is in `web/e2e/library.spec.ts`.

`web/e2e/shell.spec.ts` opens each page at the widths of a phone and a desktop and checks it there in both themes.
`web/e2e/focus.spec.ts` follows the keyboard focus through the main actions, accepted and refused; it answers the API
itself, so that a request can be held and every refusal can be had. Two specs run at the same time at most. Those that
use the service run one after the other, and only the specs listed as independent in `web/e2e/playwright.config.ts` run
next to them. A new spec is not independent until you add it there.

`web/e2e/helpers.ts` holds what the specs share: the themes, the width of the screen, the accessibility check, and how a
folder is connected, read again and compared. The accessibility check also fails on a text whose contrast axe could not
measure.

Arguments after `--` go to Playwright: `task test:e2e -- --headed`. When a test fails, the script prints the log of the
service. `E2E_READY_TIMEOUT` changes the 30 seconds the service gets to become ready.

## Adding a page for a component test

Some behaviour jsdom does not model: the top layer of a dialog, the inertness of the page behind it, focus. A component
is tested in the browser on a page that exists for the test when no end-to-end test of a feature page reaches the
behaviour (the comment of each page under `web/src/pages/dev/` says what it keeps for), and the page goes when one does.
There are two: the dialog at `/__harness/dialog`, on a long page that also shows what the bar of the sections covers;
and a sample song page at `/__harness/song`, which tries the visual rules for the settings of a rig with made-up data
and goes with the first real page of them. To add one:

1. Write the page under `web/src/pages/dev/`, as `DialogHarness.vue` is written.
2. Add its route to the block of `web/src/router.ts` that is guarded by `import.meta.env.DEV`, with a path that starts
   with `/__harness/`. That condition is false in a production build, so the page is not in the built application.
3. Write the test in `web/e2e` and open the page at `http://127.0.0.1:` and the port `TONESMITH_E2E_HARNESS_PORT`
   (default 5199) as `web/e2e/components.spec.ts` does. `web/e2e/playwright.config.ts` starts a Vite server on that
   port next to the service for the run, and it passes the paths of the service on, as `task dev` does, with the host
   of the service's public address (`TONESMITH_DEV_PROXY_HOST`) in place of the harness's own, which the service
   would refuse.

## Changing the API, a migration or a query

Three sources are written by hand and the code that follows from them is generated and committed: the API, the
migrations and queries of the database, and the interfaces that the tests mock. Change the source, run `task
generate`, and commit both.

| You change | Edit | Also |
|---|---|---|
| An operation of the API | `api/openapi.yaml` | The steps are in [API](API.md#changing-the-api) |
| The database schema | Add a file to `internal/store/migrations`, named like the others (five digits for the next number, an underscore and a name), with a `-- +goose Up` and a `-- +goose Down` section. Until the first release (no `v*` tag) correct a migration in place instead, and [recreate the database](#after-a-migration-changed-in-place) | Add the number to `wantApplied` in `internal/store/db_test.go`. SQL files are ASCII only; the hook `sql-ascii` refuses the rest |
| A query | A `.sql` file in `internal/store/queries`, in the `-- name: Ping :one` form that sqlc reads | Use the generated method from `internal/store/dbq` |
| An interface that the tests mock | The interface | `task generate:mocks` writes its mock again. A new mock package needs its `mockgen` line and its directory in the `rm -f` line of `generate:mocks`, and goes into `GENERATED_PATHS` of `Taskfile.yml`, `uncounted` of `scripts/coverage.mjs` and `sonar.exclusions` of `sonar-project.properties` |

`task generate` runs the generators of the API, the queries and the mocks; `task generate:sqlc`, `task generate:api` and
`task generate:mocks` run one of them. `task generate:check` fails when what is committed is not what the sources give. The service applies a migration when it starts and only moves forward (see
[Upgrades](DEPLOYMENT.md#upgrades)), so once a release is tagged (a `v*` tag, see [Releasing](RELEASING.md)) a change
to a migration that someone has run is a new migration. Before the first release no installation exists besides your
own, and a migration is corrected in place: the hook `.claude/hooks/migrations-append.sh` allows the edit until a `v*`
tag exists.

### After a migration changed in place

A database that applied the old text keeps the old schema, and the service does not apply the migration again, so
recreate it. For the development database run `task db:reset` and then `task dev` (or `task db:up`): the volume is
deleted, so the schema is created again from the migrations. The test databases need no step: the tests build their template
database under a name that carries a fingerprint of the migrations (`ts_tmpl_` and the fingerprint), so a changed
migration gets a new template on the next run. The old templates stay on the server until `task db:reset` or until you
drop them (`DROP DATABASE`) on a server of your own named by `TONESMITH_TEST_DATABASE_URL`. A database of your own
that holds data you need to keep must be migrated by hand or recreated.

By hand, one that was made before folders could be sorted as songs needs this. Without it, saving "Songs by artist" or
"One song" fails:

```sql
ALTER TABLE placements DROP CONSTRAINT placements_choice_check,
    ADD CONSTRAINT placements_choice_check
        CHECK (choice IN ('new', 'entry', 'single', 'songs', 'song', 'left_out'));
```

## Changing the logo or the icons

The artwork is two drawings: `docs/assets/logo.svg`, the full logo for the README, the documents and the icons of 180 px
and up, and `web/public/icon.svg`, a simpler drawing for the tab and the top bar, where the details of the full logo blur. Edit a drawing, then run `task generate:icons` and commit the drawing and the five
files it renders into `web/public`: `favicon.ico`, `apple-touch-icon.png`, `icon-192.png`, `icon-512.png` and
`icon-maskable-512.png`. The task is not part of `task generate`, because the bytes of a PNG change with the version of
Chromium. It fails when the drawing of the maskable icon reaches beyond a circle of 80 % of its width, the part that a
launcher never cuts. Look at the result: the unit tests only check the sizes. The task also stops when `logo.svg` no longer holds `rx="120"` exactly twice (the tile and its glow) or the group
`ts-logo-glyph` exactly once, because it derives the square-cornered icons from them.

## Adding a setting

A setting of the service is a field of `Config` in `internal/config/config.go`, whose struct tags name the variable and
its default. Give it its limit in `internal/config/validate.go`, a test in `internal/config/config_test.go`, a row in
[Configuration](CONFIGURATION.md#settings) and, when a development service needs it, a line in `.env.example`. A value
that must not be shown has the type `config.Secret`.

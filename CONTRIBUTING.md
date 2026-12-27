# Contributing to ToneSmith

> ToneSmith is a personal project, maintained by one person in their free time. There is no guarantee that an issue or a
> pull request from somebody else is answered, reviewed or merged. Ask in an issue before you put work into a larger
> change, and fork the project when you need something soon.

Everything you do in this repository (set up, check, test, build, run, release) is a
[go-task](https://taskfile.dev) target in `Taskfile.yml`; CI runs the same targets. This file
lists them.

## Prerequisites

- [mise](https://mise.jdx.dev) and Docker with Compose (the development PostgreSQL in
  `compose.dev.yaml`, the container image and the end-to-end tests).
- A C compiler (gcc or clang), which the race detector of the Go tests needs. With mise and
  Docker, it is all you install by hand.
- The tools come from `.mise.toml`, the only place that names their versions, for development and
  for CI alike: Go 1.27 (builds use `CGO_ENABLED=0`; do not add a dependency that needs cgo), Node 26
  (`node` and `npm`, for the web app in `web/`), go-task, golangci-lint, sqlc, pre-commit, hadolint,
  editorconfig-checker, actionlint, vacuum (the linter of `api/openapi.yaml`), git-cliff, gitleaks, `br` (1.10.0 or newer,
  <https://github.com/Toshik1978/beads>), the issue tracker whose data is in `.beads/issues.jsonl`, and jq, which the
  Claude Code hooks, the `push-guard` plugin and `scripts/test-claude-hooks.sh` need. sonar-scanner, which only
  `task sonar` needs, comes from there too.
- Every tool floats on `latest` except where a different version does damage: sqlc and gitleaks are
  pinned exactly, because the generated files name the version of sqlc and the syntax of
  `.gitleaks.toml` depends on the version of gitleaks. `.pre-commit-config.yaml` names the same
  version of gitleaks, and `scripts/test-docs.sh` fails when it disagrees with `.mise.toml`.
  Pinning a tool on one side only would let CI and your machine disagree on code nobody changed.
- When the linter of CI disagrees with yours, run `mise upgrade`. mise offers a new release of a
  tool only after it is a day old.
- The tools are on your `PATH` when your shell has [mise activated](https://mise.jdx.dev/getting-started.html)
  or the shims directory of mise on the `PATH`; `task setup` checks that.

## Getting started

```sh
mise install
task setup
```

`mise install` comes first because go-task itself comes from `.mise.toml`. `task setup` installs
the tools again (a no-op when they are there), downloads the Go modules, installs the web
dependencies from `package-lock.json`, checks that the tools above are on the `PATH`, installs
the git hooks and the merge driver of the issue file and creates `.env`, the settings of the development service
([docs/DEVELOPMENT.md](docs/DEVELOPMENT.md#the-settings-of-the-development-service)). Run it once after cloning, and
again when `task` reports a missing tool or dependency. Then start the development environment:

```sh
task dev
```

`task dev` runs the database, the service (restarted on changes) and the web app with live
reload at <http://localhost:5183>.

[docs/DEVELOPMENT.md](docs/DEVELOPMENT.md) explains how the development environment works: what `task dev` starts, the
`.env` file that holds the settings of the development service, how to start the database from nothing, how the tests
differ and what to edit to change the API, a migration, a query or a setting.

## Commands

`task` (or `task --list`) shows the targets with their descriptions.

Everyday:

| Command | What it does |
|---|---|
| `task setup` | Install the tools of `.mise.toml`, download Go modules, install web dependencies, verify the tools, install the git hooks and create `.env` |
| `task check` | Every check of CI but the end-to-end tests, the coverage floors, the audit and the commit messages: generated-code freshness, format check, lint, the scan for secrets, tests (Go, web, scripts) and the web build |
| `task test` | The Go tests (against PostgreSQL, started for you), the web tests and the script tests |
| `task lint` | golangci-lint, vacuum on `api/openapi.yaml` with `api/vacuum.yaml`, the web linters, actionlint on the workflows, hadolint on the Dockerfile (the hook runs it on a commit; CI runs it here, so a commit made with `--no-verify` is linted too), and editorconfig-checker on every tracked file against `.editorconfig` (`.editorconfig-checker.json` lists what it leaves out: the files of Spec Kit, the generated files, and the vendored job queue schema) |
| `task fmt` | Format the Go code |
| `task generate` | Regenerate the code from `api/openapi.yaml`, the migrations and the queries, and the mocks of the interfaces |
| `task build` | Build the web app, then `bin/tonesmith`, which embeds it |
| `task dev` | Run the development environment |
| `task test:e2e` | Run the Playwright end-to-end tests against the built service; CI runs them too, in a job of their own |

Before a push, run `task check`. When the change touches the web app or the API, run
`task test:e2e` as well: CI runs the end-to-end tests in a separate job that `task check` does
not cover.

The rest:

| Command | What it does |
|---|---|
| `task hooks` | Install the git hooks and the merge driver of the issue file (`task setup` does it) |
| `task audit` | Check the Go and web dependencies for known vulnerabilities; CI runs it, `task check` does not |
| `task lint:secrets` | Scan the whole history for secrets with gitleaks (the hook scans each commit; CI scans the history, so a commit made with `--no-verify` is scanned too) |
| `task lint:commits` | Check that the commits of a range follow Conventional Commits with the commit-msg hook: `task lint:commits -- BASE [HEAD]`, `origin/main HEAD` without arguments; CI checks each pull request and push to `main` |
| `task cover:check` | Measure the Go and web coverage and fail below the floors of `Taskfile.yml`; CI runs it, `task check` does not |
| `task cover` | Run the Go tests with the race detector and coverage into `coverage/`; on a failure it prints the output of what failed |
| `task cover:floors` | Fail when the coverage of the reports already in `coverage/` and `web/coverage/` is below the floors; CI runs it once its Go and web jobs are done |
| `task web:cover` | Run the web unit tests with coverage into `web/coverage/` |
| `task sonar` | Produce the reports (golangci-lint, Go and web coverage, Go test results) and analyse the code on SonarQube, project key `ToneSmith`; fails on a red quality gate. Needs `SONAR_HOST_URL` and `SONAR_TOKEN` in the environment ([docs/DEVELOPMENT.md](docs/DEVELOPMENT.md#sonarqube)) |
| `task sonar:scan` | The analysis alone, with the reports already in `coverage/` and `web/coverage/`; CI runs it after a push to `main` |
| `task fmt-check` | Fail if any Go file is not formatted |
| `task generate:sqlc` | Generate `internal/store/dbq` from the migrations and queries |
| `task generate:api` | Generate the Go server interface and the TypeScript types from `api/openapi.yaml` |
| `task generate:mocks` | Generate the mocks of the interfaces that the tests use with `go tool mockgen` (go.uber.org/mock) |
| `task generate:check` | Fail if the committed generated code is out of date |
| `task generate:icons` | Render the icons in `web/public` from `docs/assets/logo.svg` and `web/public/icon.svg`; commit the result (not part of `generate`: the bytes of a PNG change with the version of Chromium) |
| `task test:scripts` | Run the shell tests of the scripts |
| `task test:changed` | Run the tests of what changed since the branch left `origin/main`, or since the commit after `--`: the changed Go packages without the race detector, the web tests that a change reaches, and the script tests when anything else changed |
| `task dev:setup-link` | Print a one-time setup link for the development administrator (`EMAIL=admin@example.com` is the default); `task dev` must have run once on the database |
| `task db:up` | Start the development PostgreSQL and wait until it is healthy |
| `task db:down` | Stop it and keep its data |
| `task db:reset` | Stop it and delete its data |
| `task clean` | Remove the build output: binaries, the image archive, the web build, coverage and test reports (keeps `web/node_modules`, `.env` and the database) |
| `task clean:all` | `task clean`, and also remove `web/node_modules`, the development database and the image `tonesmith:local`, after a prompt (`--yes` skips it); `task setup` brings back what development needs |
| `task build:image` | Build the container image for the local platform, tagged `tonesmith:local` |
| `task smoke:image` | Smoke-test a container image (`task smoke:image -- IMAGE`, default `tonesmith:local`) |
| `task changelog` | Prepend the section of the next release to `CHANGELOG.md` |
| `task release:snapshot` | Build the release image for `linux/amd64` and `linux/arm64` locally, publishing nothing |
| `task web:install` | Install the web dependencies (`npm ci`) |
| `task web:lint` | ESLint and the Prettier check on the web app |
| `task web:test` | The web unit tests (Vitest) |
| `task web:build` | Type-check and build the web app into `web/dist` |
| `task web:generate:api` | Generate the TypeScript types of `api/openapi.yaml` |
| `task web:e2e:browser` | Install the Chromium build the end-to-end tests run in |

The Go integration tests need PostgreSQL. `task test` starts the development database; to use
a server of your own, set `TONESMITH_TEST_DATABASE_URL` to a connection URL for a role that
may create databases. Arguments after `--` go to the tool behind a target, for example
`task test:e2e -- --headed`.

What each kind of test needs and how the end-to-end tests keep your development data safe is in
[docs/DEVELOPMENT.md](docs/DEVELOPMENT.md#tests).

`scripts/test-docs.sh`, part of `task test`, checks what a file can say about another file: that every relative link
and anchor of the documents resolves, that `README.md` and the index link to every document, that the documents have
upper-case names, that every `task` command the guides show is a public target and every public target is documented
here, that the versions of Go, Node and gitleaks agree with `.mise.toml`, and that the paths the guides name exist. It
reads no Go or TypeScript source. A table or a sentence that must match the code, such as the configuration keys and
their defaults, the security headers or the
packages of `internal/`, is not checked by a script: whoever changes the code updates that text in the same commit, and
the reviewer looks for it.

## Commit conventions

Commit messages follow [Conventional Commits](https://www.conventionalcommits.org): a type,
an optional scope and a short imperative summary, for example `feat: list the tabs of a user`
or `fix(web): keep the focus in an open menu`. The usual types are `feat`, `fix`, `docs`,
`refactor`, `test`, `build`, `ci` and `chore`; a breaking change is marked with `!` or a
`BREAKING CHANGE:` footer. Keep commits small and focused, and work on a branch, not on `main`.

The commit-msg hook rejects a message that does not follow the convention, and CI checks the
commits of every pull request with the same hook (`task lint:commits`), so a commit made with
`--no-verify` is caught there. The changelog is generated from the messages (`task changelog`, git-cliff), so the summary is what users of a
release read.

Dependabot opens its pull requests monthly with the scopes `build(deps)`, `build(deps-dev)` and
`ci(deps)`, which the changelog leaves out. The versions it does not read are those the comment at
the top of `.github/dependabot.yml` lists; they move by hand. A gitleaks update of
`.pre-commit-config.yaml` also needs `.mise.toml`, and `scripts/test-docs.sh` says so.

The hooks `task setup` installs run in stages:

- On commit: formatters and linters on the staged files, a check that SQL files are ASCII and
  a secret scanner (gitleaks).
- On push: `task lint`, and `task test:changed`, which runs the tests of what the push changes, the Go
  tests without the race detector. CI runs every test, with it. A push to `main` also runs `task sonar`, which takes
  some minutes and refuses the push when the quality gate is red. It needs `SONAR_HOST_URL` and `SONAR_TOKEN`.
- After a checkout, a merge, a rebase or an amend: the issue database of `br` is rebuilt from
  `.beads/issues.jsonl` of the branch, because the database is one per clone and the file one per
  branch. When the database has unflushed changes, the rebuild would delete them, so the hook skips
  it, prints the message and exits 0. Then run `br sync --flush-only` (the changes go into the file of
  the branch checked out now) and `br sync --import-only --rebuild`.

The hooks run what the checked-out tree holds: after `gh pr checkout` of a pull request from somebody else, their version
of `scripts/beads-sync.sh` and of `.pre-commit-config.yaml` runs before you have read it. Read such a branch with
`gh pr diff` first, or check it out in a clone without the hooks.

`task hooks` also sets the merge driver of `.beads/issues.jsonl` (`merge.beads.driver`), which merges
the file issue by issue. `.gitattributes` only names the driver; git takes its command from the
configuration of the clone, and a clone without it merges the file line by line.

Publishing is also your call when you work with Claude Code: `.claude/settings.json` enables the `push-guard`
plugin (the marketplace of Toshik1978, <https://github.com/Toshik1978/claude-code-plugins>), whose hook asks you
before any `git push` or `gh pr create`, `gh pr ready` or `gh pr merge`, even in bypass-permissions mode, and refuses
a force push, `--mirror`, `--all`, `--prune` and a branch delete. It needs jq: without it the plugin steps aside and
lets every command through. Claude Code offers to install the plugin when you trust the repository. Personal settings
go into `.claude/settings.local.json`, which Git ignores.

Three more hooks in `.claude/hooks` guard the shared checkout: `git-stash.sh` refuses `git stash` (commit, make a fixup
or use a worktree instead; `git stash list` and `show` stay), `beads-flush.sh` reminds you to run
`br sync --flush-only` before `git add` names `.beads/`, and `migrations-append.sh` refuses to edit a migration that is
already committed once a `v*` tag exists, because migrations are then append-only; before the first release they are
corrected in place. They need jq too; without it each one reports a hook error that its guard is off.
`scripts/test-claude-hooks.sh` tests them, and checks that `.claude/settings.json` registers each one.

`.claude/skills` holds four procedures of this repository besides the Spec Kit commands: `quality-gate` (what
`task check`, `task test:e2e` and the image build run, and that the full gate runs at the end of each feature, while
each piece of work in between runs only its focused tests), `releasing`, `run-epic` and `run-beads`. `.claude/rules`
holds short rules that Claude Code loads when it reads a Go, web, SQL or test file; they point at the constitution and
the docs.
`scripts/test-claude-skills.sh` checks their structure, not their wording: the front matter of each skill, the paths of
each rule, and that every `task` command they name exists.
`CLAUDE.md` is the short guide for coding agents; it points at the constitution, these hooks, the rules and the
skills, and the script checks its `task` commands the same way.

Do not bypass a Git hook; fix what it reports. The repository must be safe to publish at any time:
no secrets, no real personal data, only synthetic fixtures and addresses on `example.com`.

## Starting a feature

Every feature starts with a brainstorm (`superpowers:brainstorming` in Claude Code), never with `/speckit-specify`
directly. It settles what the feature is for, how big it is and which approach it takes. Its size decides what follows:

- A small change is planned and built from the brainstorm, tracked in beads.
- A project goes on with Spec Kit: `/speckit-specify`, which gets the outcome of the brainstorm as its input, then
  `/speckit-clarify`, `/speckit-plan`, `/speckit-tasks` and `/speckit-analyze`. The spec, the plan and the tasks are
  reviewed, imported into beads and executed test-first (`/speckit-superpowers-execute`, not `/speckit-implement`).

## Test-first

ToneSmith is developed test-first, and the project constitution
(`.specify/memory/constitution.md`) makes it non-negotiable:

- Every behaviour change starts with a failing test that shows the missing behaviour. Run it
  and see it fail for the expected reason before you write the implementation.
- Red, then green, then refactor. Code written before its test is deleted and rewritten
  test-first, not given tests afterwards.
- A bug fix comes with a regression test that fails without the fix.
- Tests are deterministic: no reliance on the wall clock, the network, real external services or
  test order. Time, randomness and integrations are injected.
- The same applies to the Go backend and the web app. Tests that need PostgreSQL run locally
  with one command, `task test`.

A change is ready to merge when `task check` and `task test:e2e` pass, new behaviour was written test-first and
review found no unresolved problems.

A type is not held to an interface by a line like `var _ Interface = (*T)(nil)`: the code that uses the type as the
interface stops compiling when the type no longer fits it. A rule of the `ruleguard` check of `gocritic`
(`.golangci/rules.go`), part of `task lint` and so of `task check`, reports such a line with the file and the line in a
Go file that is not generated (a single `var _ T = ...`, also alone in a `var ( )` group; a group of several
declarations is not looked into, so review holds that case). Where nothing in the code uses the type as the interface (a library
that looks for it by a type assertion at run time), a test asserts the interface at run time instead.

## Spec references

Production code, that is the Go and web sources, the migrations, the `Dockerfile`, the scripts, the workflows and the
documents in `docs/`, names no spec: a comment gives its reason in its own words, because a reader of a release has no
`specs/` to look in, and a requirement is only a number there. A test may name the requirement it proves, as a pointer
to more detail, once per file and id.

- In a test a reference names its spec by number, so it stays unambiguous when another spec arrives: `001/FR-046`,
  `001/SC-004`, `001/US6` (also `001/US6 scenario 8`) and `001/data-model.md`, `001/contracts/cli.md`. Inside `specs/`
  a bare id means the spec it is in.
- No task id (`T012`) stands outside `specs/`: every spec numbers its tasks from `T001`, so an id names no task. Name
  the work in words.
- `api/openapi.yaml` is read by API users, so it names no requirement and no spec file; it links to the published
  documents in `docs/` instead.
- A change of specified behaviour updates the spec, its design documents and every reference to them in the same
  commit. `git grep '001/FR-046'` finds the references in tests.
- `scripts/test-spec-refs.sh`, part of `task check`, fails on a reference in production code, on a reference in a test
  that names no spec or points to an id or a document the spec does not have, and on a task id. Whether the text still
  says what the spec says is for the author and the reviewer.
- The HTTP API of a feature is written first in `specs/<feature>/contracts/openapi.yaml`, as principle VI of the
  constitution asks. When the feature is built, that file is replaced by a pointer to `api/openapi.yaml`, which is then
  the one description and is changed alone (see [docs/API.md](docs/API.md#changing-the-api)). Nothing compares the two
  files.

## Releasing

A release is a tag on a commit whose `CHANGELOG.md` has the section of its version, and the release workflow does the
rest. The steps, what the workflow does and what to do when it fails are in [docs/RELEASING.md](docs/RELEASING.md); how to
run a released image is in [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md).

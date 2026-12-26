---
name: quality-gate
description: Run and read ToneSmith's quality gate - what `task check`, `task test:e2e` and the image build run, why each step is there, how to read a failure, and when to run the full gate (at the end of each feature) versus focused tests (after each task). Use before calling a feature done, before a release, or when a gate step fails.
---

# Quality gate

The gate is three commands. CI runs the same Taskfile targets, spread over parallel jobs (`scripts/test-require-ci.sh`
fails when it leaves out a step of `task check`), so a green local gate is a green CI, short of SonarQube (run
`task sonar` too before you ask for a push to `main`; its hook refuses the push on a red gate), the coverage floors, the
vulnerability audit and the check of the commit messages (`task lint:commits`) that only CI runs. When only
documents changed since the last green commit of `main`, CI skips the tests of the code (`scripts/ci-scope.sh`).

```bash
task check       # generated code, format, lint, secrets in the history, Go + web + script tests, web build
task test:e2e    # Playwright against the built service and a scratch database
task build:image && task smoke:image   # the image builds, starts, reports ready and is reported healthy
```

## When to run it

**The full gate runs once, at the end of each feature, never after every task.** It takes minutes, and running it
per task slows development for no gain. After each task, run the focused tests of what changed:

| Changed | Focused check |
|---|---|
| A Go package | `go test -race ./internal/<pkg>/...` and `golangci-lint run ./internal/<pkg>/...`. Database tests need `TONESMITH_TEST_DATABASE_URL`: `task db:up` prints it; without it they skip, with a message |
| The web app | `cd web && npx vitest run <files>`, and `npx eslint <files>` there |
| A script, a workflow's permissions | the matching `scripts/test-*.sh` or `scripts/*_test.sh` |
| `api/openapi.yaml`, a migration, a query | `task generate`, then the tests of the packages that use it; for the document, also `vacuum lint --fail-severity warn --ruleset api/vacuum.yaml api/openapi.yaml` |
| One end-to-end spec | `task test:e2e -- <spec>.spec.ts` |

Before the work is called done at the end of a feature or an epic, and before a release, the full gate passes on the
tip, the image build included (it proves the Dockerfile still builds and the image starts). A merge needs `task check`
and `task test:e2e` (`CONTRIBUTING.md`), which CI runs on every pull request; the image is built by the release
workflow, so its step is for the end of a feature and a release.

## What each step does, and why

`task check`, in its order:

1. **`generate:check`** - regenerates the code from its sources and fails when the committed output differs. It compares
   with the git index, so stage or commit the generated files first. Fix: `task generate` and commit the result.
2. **`fmt-check`** - `golangci-lint fmt --diff`. Fix: `task fmt`.
3. **`lint`** - `golangci-lint run ./...` with `.golangci.yml` (zero issues; a `//nolint` names its linter and gives a
   reason), vacuum on `api/openapi.yaml` with the rules of `api/vacuum.yaml` (a warning fails too), `actionlint` on
   the workflows, hadolint, editorconfig-checker, then `task web:lint`: ESLint, the Prettier check and a type check of
   `web/e2e`. Then **`lint:secrets`**: gitleaks on the whole history with `.gitleaks.toml`.
4. **`test`** - the Go tests with the race detector, then the few with very large inputs without it
   (`scripts/go-plain-tests.sh`), against PostgreSQL (`db:up` starts it unless
   `TONESMITH_TEST_DATABASE_URL` is set; CI runs them once, with coverage, through `task cover`, which prints only
   what failed), the web unit tests (Vitest, jsdom) and `test:scripts`, every
   `scripts/test-*.sh` and `scripts/*_test.sh`. The script tests run the scripts on real input and check the links, task names and
   tool versions of the documents, the permissions of the workflows, the spec references, the Claude Code hooks (run on
   made-up tool calls) and the structure of the settings, skills and rules (not their wording). That a document still
   says what the code does is for review, not for a script.
5. **`web:build`** - `vue-tsc` type-checks the whole web app, then Vite builds it. Vitest does not type-check, so a
   type error shows only here.

`task test:e2e` builds `bin/tonesmith` (web app embedded), starts the development database, installs Chromium and runs
`scripts/e2e.sh`: the service in DEV mode on a scratch database that is dropped at exit, Playwright in `web/e2e`. It is
the only step that runs the real service in a browser; `task check` does not cover it, and CI runs it as a separate job.

`task build:image` builds the Dockerfile: the web stage builds the web app, the build stage compiles the static binary
with it embedded, and the binary goes onto a distroless base. The build runs no test and no freshness check: `task check`
runs both. `task smoke:image` checks that the image runs as non-root, has no shell, reports ready and is reported healthy by its `HEALTHCHECK`. The release
workflow builds and smoke-tests the same image, so a break here is a failed release later.

## Reading a failure

- **Read the first failure, not the last line.** `task` stops at the first failing step and prints the command it
  ran (`task: Failed to run task "check": ...`); scroll up to that step's own output.
- **Script tests** print `== scripts/test-<name>.sh` before each script and a `FAIL <what>` line per broken check. Run
  that one script again on its own.
- **A database test that "skipped"** in a focused run means `TONESMITH_TEST_DATABASE_URL` was not set; in `task test`
  the database is started for you, so a skip there is a real problem.
- **`generate:check` failing on a clean tree** means a source changed without regenerating, or the sqlc version
  differs from `.mise.toml` (the generated files name it). `mise install` first.
- **The lint of CI disagrees with yours**: `mise upgrade` (golangci-lint floats on `latest`).
- **An end-to-end failure** prints the service log. The trace of a failed test is kept in `test-results` under
  `web/e2e` (`cd web && npx playwright show-trace <trace.zip>`); `task test:e2e -- --headed` shows the browser.
- **Never fix a failure by weakening the check** - no skipped test, no new `//nolint` without a reason, no lowered
  coverage floor. Fix the code, or stop and ask.

## Not part of the gate

`task cover:check` (the coverage floors of `Taskfile.yml`) and `task audit` (known vulnerabilities, needs the network)
run in CI; run them before a release or when you added code. `task release:snapshot` builds the multi-architecture
image; the releasing skill uses it.

Where each command comes from: `CONTRIBUTING.md` (the list of tasks) and `docs/DEVELOPMENT.md` (what each kind of test
needs).

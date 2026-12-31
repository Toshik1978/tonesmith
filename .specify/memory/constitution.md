# ToneSmith Constitution

ToneSmith is a self-hosted, multi-user toolbox for guitar players. It brings together tab
catalogues, theory and practice books, backing tracks, an AI generator of guitar rigs, and the
player's own notes. It is a Go server with a Vue web UI, backed by PostgreSQL. It may later run as
a hosted multi-tenant service; every decision below keeps that path open.

## Core Principles

### I. Test-First (NON-NEGOTIABLE)

- Every behavior change MUST start with a failing test that demonstrates the missing behavior.
  Implementation follows only after the test has been observed to fail for the expected reason.
- Red → Green → Refactor is mandatory. Code written before its test MUST be deleted and rewritten
  test-first, not back-filled with tests.
- Bug fixes MUST include a regression test that fails without the fix.
- Tests MUST be deterministic: no reliance on wall-clock time, network, real external services,
  or test ordering. Time, randomness, and integrations are injected.
- This applies equally to the Go backend and the Vue frontend.
- Integration tests that need real infrastructure (PostgreSQL) MUST be runnable locally with one
  Task command.

Rationale: players trust the product with a library and notes built over years; regressions are
costly and often invisible without tests.

### II. Respect for Rights, Honest Output

- Files a user adds (tabs, books, backing tracks) are private to that user. ToneSmith MUST NOT
  share, publish, or redistribute them, to other users of the instance included. The one
  exception: an administrator may share a connected folder with every user of the instance after
  confirming that they have the right to share all of it; ToneSmith warns, records who confirmed it,
  and never claims to have checked it.
- External catalogues are linked to, or searched through interfaces whose terms permit it.
  ToneSmith MUST NOT scrape a site against its terms, circumvent access control or copy
  protection, or store a copy of third-party content the user did not add.
- The repository and the image MUST ship only original, public-domain, or openly licensed musical
  content, with its source and license recorded in `NOTICE`.
- AI output (guitar rigs and any later generated content) MUST be marked as generated. It MUST NOT
  present an invented setting, piece of gear, or artist's setup as a documented fact; a claim about
  a real artist or recording names its source or is labelled as an approximation.
- Sending a user's files or notes to an external provider MUST be started by that user, and the UI
  MUST say what is sent and to whom.

Rationale: most music material is copyrighted, and a public project survives only if it stays
clearly on the right side of that; a player who follows a made-up "original" rig is misled.

### III. User-Owned Library

- Users own what they add and write: files, catalogue entries, notes, practice records, and rigs.
  ToneSmith is the master copy of what users write and upload, but for a file they add to a
  connected folder, and MUST NOT change or delete it without the user's action.
- An uploaded file MUST be kept byte for byte as it was uploaded. Derived data (extracted text,
  previews, metadata) is stored apart from it and can be rebuilt. The files of a connected folder
  belong to that folder, which is their master copy: ToneSmith MUST NOT change, rename, replace or
  delete anything that is in it, but for its own unfinished files and folders that it made for them
  and that are still empty. It MAY add a new file there, with the folders that the file needs, when
  a user adds one, and only to a folder of that user for which an administrator allowed it. It keeps
  what the user adds about the files of a folder apart.
- What the user wrote MUST stay distinguishable from what was imported or generated, and an import
  or a generation MUST NOT overwrite it silently.
- Users MUST be able to export all of their data in documented, open formats and to delete it.

Rationale: a library and practice notes grow over years; they must outlive any single feature and
be portable to another tool.

### IV. Multi-User & Self-Hosted from Day One

- Every persisted record of user data MUST be owned by a user (and, when introduced, a tenant).
  Every query and handler MUST scope access by the authenticated principal; there are no unscoped
  data paths outside explicit admin code.
- Each new data access path to user data MUST have a test proving one user cannot read or modify
  another user's data.
- Settings are split into instance-wide settings managed by an administrator (for example, AI and
  catalogue providers) and per-user settings (for example, instruments, gear, preferences). Users
  cannot change instance settings; administrators manage users but do not act as them.
- A single self-hosted instance MUST be deployable from documented configuration alone.

Rationale: the first deployment is self-hosted with several users; retrofitting isolation later
is far more expensive and risky than building it in.

### V. Secrets, Trust & Public Repository

- Accounts are built in and invite-only; passwords are hashed with a memory-hard algorithm and
  sessions are kept on the server. Authentication uses standard protocols and vetted libraries; no
  hand-rolled cryptography or authentication protocols.
- Administrator rights come from instance configuration, never from sign-up order.
- Credentials (API keys, access tokens) MUST be encrypted at rest with a key supplied by instance
  configuration, MUST be write-only through the API and UI once stored, and MUST NOT appear in
  logs, error messages, URLs, or commits.
- Integrations MUST request the least privilege they need.
- Personal data (notes, file names and contents, contact details) MUST NOT appear in logs, metrics
  labels, or client-facing error messages.
- Uploaded files are untrusted input: their type and size MUST be checked, and they MUST NOT be
  served in a way that lets them run script in the origin of the application.
- This repository is public. Code, specs, plans, documentation, issue records, fixtures, and
  examples MUST NOT contain secrets, personal information, private host names, or local paths, and
  use only synthetic data. The copyright notice and Git authorship are the only exceptions.

Rationale: everything committed is published at once and for good, and users entrust the instance
with their files and access to their accounts.

### VI. API-First Server, Thin Web UI

- All business logic lives in the Go server behind a documented, versioned HTTP API. The web UI
  MUST use only that public API; it holds no business rules. Interaction that belongs to the
  browser, such as playing audio or drawing a tab, is presentation, not a business rule.
- API contracts (request/response schemas, error shapes, status codes) MUST be defined before
  implementation and covered by contract tests. Breaking API changes require a new version.
- Domain logic MUST be independent of transport: HTTP handlers and commands are adapters around
  domain services that are testable without HTTP. Domain services may depend on `internal/store`,
  the only place that holds SQL on the application's tables and, with the wiring packages and a
  job package when one is introduced, the only one that knows the PostgreSQL driver. Domain
  services are tested against a real PostgreSQL.

Rationale: one source of truth for behavior, testable without a browser, and open to other
clients later.

### VII. Replaceable, Resilient Integrations

- Every external system (AI models, tab and book catalogues, sources of backing tracks, file
  storage, notifications) MUST sit behind a Go interface owned by the domain. No third-party SDK
  types leak past the adapter.
- Tests MUST NOT reach a real integration: they use a mock of its interface or recorded answers;
  checks against real services are opt-in and excluded from the default test run.
- External calls MUST have timeouts, bounded retries with backoff, and respect provider rate
  limits. Actions with side effects MUST be idempotent and record their outcome.
- Calls that cost money MUST be bounded by a limit the administrator can set.
- Prompts and generation templates MUST be versioned files in the repository, not inline string
  literals scattered across code.
- An unavailable or unconfigured integration MUST degrade only the features that depend on it; the
  user's own library and notes keep working.

Rationale: providers, APIs, and pricing change; self-hosters choose different providers or none.

### VIII. Simplicity & Idiomatic Go

- Do not overcomplicate: this is the main approach to development here. The leanest solution that
  meets the requirement MUST be chosen; a more complex one needs a reason recorded in the plan.
- Before a corner case is handled, how critical it is MUST be judged: who runs into it in real
  use, how often, and what it costs them. A case that does not happen in real life is not handled.
  A case that somebody would cause on purpose, to get at an account or at data, counts as real.
- No optimization before a measurement or a stated requirement shows that it is needed.
- The same bar holds for reviews: a finding names the real situation in which it does harm. One
  that cannot is noted at most, not fixed, and gets no code or test.
- Prefer the standard library. A new third-party dependency MUST be justified in the plan
  (what it replaces, why the standard library is insufficient, maintenance status).
- YAGNI: build for current, specified requirements. Abstractions need at least two concrete
  uses or a principle above that demands them.
- No package-level mutable state and no `init()` side effects; dependencies are passed
  explicitly. `context.Context` is the first parameter of any I/O-bound function and is never
  stored in structs.
- Errors MUST be wrapped with context (`fmt.Errorf("...: %w", err)`) at package boundaries and
  checked with `errors.Is`/`errors.As`. No silent error discards.

Rationale: a single maintainer working with agents must be able to read, change, and trust
every part of the codebase. Agents add code cheaply, and every guard against something that never
happens still has to be read, tested, and maintained.

### IX. Observable by Default

- Logging uses `log/slog` with an injected logger (never the global logger), lowercase
  messages, and `snake_case` keys.
- Every request and background job carries a correlation ID propagated through context and
  included in logs.
- Failures of external calls MUST be logged once, at the boundary that handles them, with
  enough context to diagnose without reproducing, and without personal data (see V).

Rationale: self-hosters debug from logs alone; structured, consistent logs make that possible.

## Technology & Quality Constraints

- Backend: Go 1.27 (per `go.mod`), module `github.com/Toshik1978/tonesmith`. Builds MUST use
  `CGO_ENABLED=0`; dependencies that require cgo are not allowed.
- Database: PostgreSQL is the only supported database. Queries are written in SQL and compiled
  with sqlc; no ORM. Schema changes are versioned migration files.
- Generated code (sqlc and similar) is committed; CI MUST fail if it is out of date.
- Frontend: Vue 3 single-page application under `web/`, with its own lint, format, and test
  toolchain wired into Task and pre-commit.
- Container: multi-stage `Dockerfile` whose final image is distroless Debian running as
  nonroot. A feature MUST NOT depend on tools absent from that image unless an amendment to
  this constitution allows it.
- Companion services: none. A separately deployed service that ToneSmith calls needs an amendment,
  and is then optional and behind an integration interface (principle VII).
- Configuration comes from environment variables; a `.env` file is read for local development and
  is never committed. `.env.example` documents it with made-up values.
- Deployment: production is the container image plus configuration, pointed at an existing
  PostgreSQL. Compose files exist only for local development and tests.
- Tools: `.mise.toml` is the only place that names the tools of development and CI.
- Task runner: `Taskfile.yml` (go-task) is the single entry point for build, test, lint,
  generate, and run. CI invokes Task targets, not ad-hoc commands.
- Lint and format: `golangci-lint` with the repository `.golangci.yml` MUST pass with zero
  issues. `//nolint` directives MUST name the specific linter and give a justification.
- pre-commit hooks MUST run formatters, linters, and a secret scanner.
- Releases: Semantic Versioning tags; the changelog is generated with git-cliff from
  Conventional Commits.
- License: MIT. New dependencies MUST have MIT-compatible licenses.

## Development Workflow

- Every feature starts with a brainstorm that settles its intent, size, and approach with the owner;
  no feature starts at `/speckit-specify`. What the brainstorm sizes as a project is then specified
  with Spec Kit (`/speckit-specify` → `/speckit-clarify` → `/speckit-plan` → `/speckit-tasks`). All
  work is tracked in beads. Each plan MUST include a Constitution Check against the principles above.
- Specs, plans, and documentation MUST be self-contained: they describe ToneSmith on its own
  terms and MUST NOT cite other projects as templates or precedents.
- Feature work happens on a branch, never directly on `main`. The initial scaffold is the only
  exception.
- A change is mergeable only when: tests pass (`go test -race ./...` and frontend tests), lint
  passes, new behavior was written test-first, and review found no unresolved constitution
  violations.
- Any deviation from a principle MUST be recorded in the plan's Complexity Tracking section with
  the reason and the simpler alternative that was rejected.
- Commits are small and focused; messages follow Conventional Commits (`feat:`, `fix:`, `docs:`,
  `refactor:`, `test:`, `chore:`).

## Governance

- This constitution supersedes other practices and guidance in the repository. Where a runtime
  guidance file (e.g., `CLAUDE.md`) conflicts with it, the constitution wins and the guidance
  file is corrected.
- Amendments are made via `/speckit-constitution`, reviewed as a normal pull request, and MUST
  include a version bump and rationale.
- Versioning follows Semantic Versioning:
  - MAJOR: removing or redefining a principle in a backward-incompatible way.
  - MINOR: adding a principle or section, or materially expanding guidance.
  - PATCH: clarifications, wording, and typo fixes.
- Compliance is checked at plan time (Constitution Check), during code review, and by
  `/speckit-analyze` before implementation. Unjustified violations block merge.

**Version**: 1.3.0 | **Ratified**: 2026-12-26 | **Last Amended**: 2026-12-31

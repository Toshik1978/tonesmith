---
paths:
  - "**/*.go"
---

# Go

The rules are the constitution's (`.specify/memory/constitution.md`, principles IV to IX); this is what they mean at the
keyboard. `docs/ARCHITECTURE.md` says where things live.

- **SQL lives in `internal/store`**, written as sqlc queries; the domain packages use `internal/store/dbq` and never
  import the PostgreSQL driver (depguard refuses it outside the packages `.golangci.yml` names).
- **Every query and handler is scoped to the signed-in user**; a new data path comes with a test that one user cannot
  read or change another's data.
- **No package-level mutable state, no `init()`**; dependencies are passed in. `context.Context` is the first parameter
  of anything that does I/O and is never stored in a struct.
- **Errors are wrapped at package boundaries** (`fmt.Errorf("...: %w", err)`) and matched with `errors.Is`/`errors.As`;
  none is dropped.
- **Logs use the injected `*slog.Logger`**: lower-case messages, `snake_case` keys, no personal data and no secret.
- **Time and randomness come from `internal/clock`**: code takes a clock and a source of random bytes instead of asking
  the system, so tests can fake them (record IDs are the exception).
- **Never edit generated code**: `internal/store/dbq` and `internal/httpapi/gen` come from `task generate`.
- **No `var _ Interface = (*T)(nil)`** (the `ruleguard` check of `gocritic` reports it, from `.golangci/rules.go`). A
  `//nolint` names its linter and says why.
- **A new dependency** is justified in the plan: what it replaces and why the standard library is not enough. Builds
  are `CGO_ENABLED=0`, so nothing that needs cgo.
- Production code names no spec and no task id: a comment gives its reason in its own words. A test names the
  requirement it proves by spec number (`001/FR-046`), once per file and id (`CONTRIBUTING.md`, "Spec references").

Focused checks: `go test -race ./internal/<pkg>/...` and `golangci-lint run ./internal/<pkg>/...`; `task fmt` formats.

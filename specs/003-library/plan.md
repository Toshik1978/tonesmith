# Implementation Plan: Library

**Branch**: `003-library` | **Date**: 2026-12-29 | **Spec**: [spec.md](./spec.md)

## Summary

An administrator connects folders of the server. A background job reads them in place, files what it finds by a documented
layout, and stores entries, facts and names in PostgreSQL. Users search all of it, open books and courses with everything
that belongs to them, play and download, and correct what was filed wrongly. Nothing in a folder is ever changed.

## Technical Context

**Language/Version**: Go 1.27 (server), TypeScript with Vue 3 (web app)

**Primary Dependencies**: present: River, pgx, sqlc, oapi-codegen. New: `github.com/Toshik1978/ebook` v0.1 (e-books, PDF,
Calibre), justified in [research.md](./research.md#5-facts-from-files); it brings `pdfcpu` and `modernc.org/sqlite`.
`golang.org/x/net/html` turns descriptions into plain text. The web app gets none.

**Storage**: PostgreSQL only: migration `00004_library.sql` ([data-model.md](./data-model.md)). The users' files stay where
they are.

**Testing**: `go test` with a real PostgreSQL and folders made by the tests; Vitest; Playwright against the built service
with a generated library

**Target Platform**: one static Linux binary in a distroless image, with the folders mounted read-only; current browsers on
computers and phones

**Project Type**: web service with an embedded single-page application

**Performance Goals**: results within a second at 10,000 files (SC-003); 3,000 files read within 10 minutes (SC-004)

**Constraints**: `CGO_ENABLED=0`; never a write to a folder; files are untrusted; no names or contents in the log; the
security policy of the app stays as it is

**Scale/Scope**: some users, tens of thousands of files, 16 operations of the API, 4 pages

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.* Both checks pass on the condition that amendment
1.2.0 ([research.md](./research.md#9-constitution)) is adopted first; it is the first task.

| Principle | How the plan meets it |
|---|---|
| I. Test-First | Each task writes its tests first. Filing, matching of renamed files and typing errors are pure functions. The clock is injected. |
| II. Rights, honest output | Private to one user unless an administrator shares a library, after a warning and a recorded confirmation (amendment). No licence is judged. Fixtures are made by the tests. |
| III. User-owned library | The folder is the master copy and is never written to (amendment). Corrections are fields of their own, beside what was read. Export and deletion are extended. |
| IV. Multi-user | Owner on every library and entry; every query takes the user. Each path has a test that another user reaches nothing. Administrators see counts, not names. |
| V. Secrets, trust | `os.Root`, limits of size, a fixed list of types shown in the browser, everything else an attachment. Errors are logged by kind, never by text. |
| VI. API-first | The API document changes before each handler; `internal/library` knows no HTTP. |
| VII. Replaceable integrations | No external service. The module `ebook` reads files in the process; its types stay inside `internal/library/facts`, and in `internal/library/calibre.go` for Calibre libraries. |
| VIII. Simplicity | No search engine, no extension of PostgreSQL, no file watcher, no table of words, no player of our own. One new dependency. |
| IX. Observable | One entry per reading with counts and duration; metrics of jobs exist; an unreachable library is shown and logged once per change of state. |

## Project Structure

### Documentation (this feature)

```text
specs/003-library/
├── spec.md
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   └── README.md        # API, configuration, layout, pages, jobs, events
├── checklists/
└── tasks.md
```

### Source Code (repository root)

```text
api/openapi.yaml
internal/
├── library/                        # libraries, entries, corrections, placements, search, access
│   ├── layout/                     # paths to entries, a pure function
│   ├── scan/                       # walking, identity, matching of renamed files
│   └── facts/                      # tabs, ID3 tags, and the adapter of the ebook module
├── config/  export/  httpapi/  jobs/  securitylog/  store/     # extended
web/src/
├── pages/                          # Library, Entry, ToSort
├── pages/admin/Libraries.vue
└── components/library/             # results, files of a book, player
web/e2e/                            # library
docs/LIBRARY.md                     # the layout, connecting, sharing; new
docs/                               # ARCHITECTURE, CONFIGURATION, DEPLOYMENT, DESIGN, DATA-EXPORT, SECURITY, THREAT-MODEL
```

**Structure Decision**: The existing layout stays. `httpapi` and `jobs` use `internal/library`, never the reverse.

## Order of work

1. **Foundation**: the amendment, configuration, migration, administration of libraries, walking and filing by layout.
2. **US1 to US3 (P1)**: search, books with their companions, opening and playing. Everything but e-books, PDFs and Calibre
   can be built before the module `ebook` is released.
3. **US4 and US5 (P2)**: To sort and corrections; renamed, missing and unreachable.
4. **US6 (P3)**: sharing.
5. **Polish**: export, documents, end-to-end tests, the measurements, the full gate.

## Complexity Tracking

No deviation.

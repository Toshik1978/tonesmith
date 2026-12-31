# Implementation Plan: Songs

**Branch**: `004-songs` | **Date**: 2026-12-31 | **Spec**: [spec.md](./spec.md)

## Summary

A song is a record of its user, to which entries of the Library and links are attached. Songs of the documented layout
come by themselves: before songs are read, a pure function compares them with the places of the files, and what differs
is stored. The start page searches songs, then the Library, then leads to the user's search sites. A file can be added to
a song: it is written beside its final place under a name that every reading ignores, and gets its final name in one step
that cannot replace a file.

**Approach**, picked by the owner on 2026-12-31: a song as a record of its own. Rejected were a song as another kind of
library entry, as a file belongs to exactly one entry, and songs that are only grouped by title and artist, as a
correction would lose the links and a song without files needs separate handling. For new files: adding them to the
user's own folder. Rejected were leaving it to the user's own syncing, as a file found on the phone then needs the
computer, and a store of ToneSmith's own, as it splits the collection.

## Technical Context

**Language/Version**: Go 1.27 (server), TypeScript with Vue 3 (web app)

**Primary Dependencies**: those that are there; no new one

**Storage**: PostgreSQL, migration `00005_songs.sql` ([data-model.md](./data-model.md)); added files go to the connected
folder of their user

**Testing**: `go test` with a real PostgreSQL and folders made by the tests; Vitest; Playwright against the built service

**Target Platform**: one static Linux binary in a distroless image; current browsers on computers and phones

**Project Type**: web service with an embedded single-page application

**Performance Goals**: start page and results within a second at 2,000 songs and 10,000 files (SC-005)

**Constraints**: `CGO_ENABLED=0`; only new files, never over another one, only where an administrator allowed it; no
titles, addresses or names of files in the log; the service contacts no search site

**Scale/Scope**: some users, thousands of songs, 15 new operations of the API, 3 new pages

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.* Both checks pass on the condition that amendment
1.3.0 ([research.md](./research.md#9-constitution)) is adopted first; it is the first task.

| Principle | How the plan meets it |
|---|---|
| I. Test-First | Each task writes its tests first. What follows from the places of files is a pure function. The clock is injected. |
| II. Rights, honest output | Sites are only linked to: no request, no reading of results, no copy of a tab. Songs are private; nothing is added to a shared library. |
| III. User-owned library | The folder stays the master copy; new files are added to it and nothing else is touched (amendment). Corrections stay apart from the names of the place. Export and deletion are extended. |
| IV. Multi-user | Owner on every song and list of sites; every query takes the user. Each path has a test that another user reaches nothing. |
| V. Secrets, trust | `os.Root`, a list of kinds, a limit of size, a name made safe. Links are `http` or `https` only. Errors are logged by kind, never by text. |
| VI. API-first | The API document changes before each handler; `internal/songs` knows no HTTP. |
| VII. Replaceable integrations | None. |
| VIII. Simplicity | No new dependency, no job, no second search engine; the list of sites is one value; the player, the files and the picker of the Library are used again. |
| IX. Observable | One log entry for each added file, with its size and library, without its name. |

## Project Structure

### Documentation (this feature)

```text
specs/004-songs/
├── spec.md
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   └── README.md        # API, pages, events, what is written into a folder
├── checklists/
└── tasks.md
```

### Source Code (repository root)

```text
api/openapi.yaml
internal/
├── songs/                          # songs, attachments, links, search sites; new
│   └── follow/                     # places of files to songs, a pure function
├── library/                        # adding a file, whether a library accepts files; extended
│   ├── layout/                     # the place of a song; extended
│   └── scan/                       # writing a new file; extended
├── export/  httpapi/  securitylog/  store/     # extended
web/src/
├── pages/                          # Songs, Song
├── pages/settings/SearchSites.vue
├── components/songs/               # rows, links, attaching, adding a file
└── components/library/             # used again
web/e2e/                            # songs
docs/SONGS.md                       # songs, links, search sites, adding files; new
docs/                               # LIBRARY, DEPLOYMENT, DESIGN, DATA-EXPORT, SECURITY, THREAT-MODEL, ROADMAP
```

**Structure Decision**: `internal/songs` uses `internal/library`, never the reverse. What touches a folder stays in
`internal/library`.

## Order of work

1. **Foundation**: the amendment, the migration, the place of a song, songs that follow the files.
2. **US1**: search, the start page, the page of a song.
3. **US2**: new songs, links, search sites.
4. **US3**: adding files.
5. **US4**: making, correcting, attaching, detaching, deleting.
6. **Polish**: export, documents, end-to-end tests, the measurement, the full gate.

## Complexity Tracking

No deviation.

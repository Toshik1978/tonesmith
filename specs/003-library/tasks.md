# Tasks: Library

**Input**: Design documents from `/specs/003-library/`

**Prerequisites**: plan.md, spec.md, research.md, data-model.md, contracts/, quickstart.md

**Tests**: There are no separate test tasks. Every task is implemented test-first: write its tests, see them fail for the
expected reason, then write the code (constitution, principle I).

**Organization**: Tasks are grouped by user story. The app works and looks whole after every task.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: can run in parallel (different files, no dependency on an unfinished task)
- **[Story]**: the user story of spec.md that the task belongs to

## Rules for every task

- Nothing opens a file of a library for writing (FR-003). Tests make their own folders and files; no real name, title or
  file goes into the repository.
- Every new path to data has a test in which another user reaches nothing and learns nothing (FR-025, SC-008).
- Names and contents of files, and the texts of errors about them, are not logged (FR-027). The tests of a job or handler
  look for a name of their fixture in the captured log.
- An operation is in `api/openapi.yaml`, with its access class, before its handler; `task generate` follows.
- Pages follow `docs/DESIGN.md`: 360 px, 44 px, keyboard, both themes. The kinds of material have their colours there.
- A task changes the documents that it makes untrue.

---

## Phase 1: Setup

**Purpose**: The rules, the setting and the tables

- [x] T001 Amendment 1.2.0 in `.specify/memory/constitution.md`, by `/speckit-constitution`
  - The two changes of research.md, decision 9, with version, date and reason. `docs/SECURITY.md` and `docs/THREAT-MODEL.md` follow where they say that files are never shared or that ToneSmith holds the master copy.
- [x] T002 [P] `TONESMITH_LIBRARY_ROOTS` in `internal/config/config.go`, `internal/config/validate.go`, `.env.example` and `docs/CONFIGURATION.md`
  - contracts/README.md "Configuration". An entry that is not absolute is refused at start; one that is missing is not.
- [x] T003 Migration `internal/store/migrations/00004_library.sql` and queries `internal/store/queries/library.sql`
  - The tables `libraries`, `files`, `entries` and `placements` of data-model.md, with their cascades and generated search columns.
  - Checks and keys for these fields as data-model.md defines them: `libraries.kind`, `libraries.state`, `libraries.path`, `libraries.shared_at`; `files.path`, `files.identity`, `files.kind`, `files.facts_state`; `entries.kind`, `entries.own_kind`, `entries.by_hand`, `entries.calibre_uuid`; `placements.choice`, `placements.entry_id`.

**Checkpoint**: `task test:go` passes with the new schema.

---

## Phase 2: Foundational

**Purpose**: Libraries that are connected and read. Every story needs them

**⚠️ CRITICAL**: No user story can begin until this phase is complete

- [x] T004 [P] Walk and identity in `internal/library/scan/`
  - Lists files with path, size and time of change through `os.Root`; names that begin with `_` or `.` are skipped (FR-010); links out of the folder are not followed; a folder that cannot be opened is an error of its own kind (FR-009).
  - The identity of data-model.md `files.identity` (research.md, decision 3).
- [x] T005 [P] Layout in `internal/library/layout/`
  - A pure function from paths to entries and to what waits (contracts/README.md "Layout of a folder"; FR-012). Kinds of files by their endings (data-model.md `files.kind`), kinds of entries as FR-011 has them. Tables of cases, odd names included; a generated folder in the layout is filed without anything left to sort (SC-005).
- [x] T006 Libraries in `internal/library/libraries.go`
  - Connect, list, change and disconnect for one user's folder (FR-001, FR-005), with data-model.md `libraries.name`, `libraries.path` and `libraries.kind`; a folder outside the roots, inside or around another library is refused (FR-002). Folders to choose from, one level at a time. Security events of contracts/README.md. Sharing waits for T027 and is refused until then.
- [x] T007 Reading in `internal/library/read.go` and `internal/jobs/libraries.go`
  - Steps 1, 2 and 4 of data-model.md "Reading" with the states of `libraries.state`; the jobs of contracts/README.md "Jobs" (FR-007) with a time limit of their own; a stop in the middle loses nothing. New, changed and gone files only; following renamed ones comes with T025.
  - One log entry per reading: counts and duration.
- [x] T008 Administration in `api/openapi.yaml`, `internal/httpapi/admin_libraries.go` and `web/src/pages/admin/Libraries.vue`
  - The administrator operations of contracts/README.md but for sharing; the page shows state, last reading and counts, never a file name (FR-006), and warns before disconnecting (FR-005).

**Checkpoint**: A connected folder of made-up files reaches `ready`, with the right counts.

---

## Phase 3: User Story 1 - I find what I own (Priority: P1) 🎯 MVP

**Goal**: One search over everything that the user may see

**Independent Test**: Connect a folder with made-up tabs, tracks and books; find each by title, person and with a typing
error; another user finds nothing.

- [x] T009 [P] [US1] Facts of tabs in `internal/library/facts/gp.go`
  - Title, artist and tuning of `.gp` files (research.md, decision 5) with limits of size; locked, damaged and older files end as data-model.md `files.facts_state` says.
- [x] T010 [P] [US1] Facts of tracks in `internal/library/facts/id3.go`
  - Title and artist from ID3v2.3 and 2.4 in all their text encodings; a wrong length never reads past the tag.
- [x] T011 [US1] Facts in the reading, `internal/library/read.go`
  - Step 3 of data-model.md "Reading": each stored by itself; what a file says is stronger than its name, and `entries.guessed` says which it is (FR-013, FR-014).
- [x] T012 [US1] Search in `internal/library/search.go`
  - research.md, decision 4: all words, prefixes, the closest words for one that matches nothing, the order of the results, why each matched, a book or course once with the matching file (FR-018 to FR-021). The words compared are only those that the user may see. Without a query: by title, page by page.
- [x] T013 [US1] `GET /library/entries` in `api/openapi.yaml` and `internal/httpapi/library.go`
- [x] T014 [US1] Page `web/src/pages/Library.vue`, `web/src/components/library/`, `web/src/router.ts`
  - Search, kinds, results with the reason, and what a user without a library sees (US1, scenario 6). The section Library is in the navigation, `/` leads there, Songs is not listed (FR-029). `StartPage.vue` and the harness for four sections go where `docs/DESIGN.md` says so.

**Checkpoint**: User Story 1 works for tabs, tracks and everything by its name.

---

## Phase 4: User Story 2 - A book has everything that belongs to it (Priority: P1)

**Goal**: One page for a book or course with all its parts

**Independent Test**: Open a paper book with companions in subfolders, and add one by hand.

- [x] T015 [US2] Entry with its files in `internal/library/entries.go`, `api/openapi.yaml` and `internal/httpapi/library.go`
  - `GET /library/entries/{id}`: files by folder, numbers in names counted as numbers; paper as FR-017 says.
- [x] T016 [US2] Paper books by hand in the same files and `web/src/components/library/PaperBookForm.vue`
  - Add, change and delete (FR-030), with data-model.md `entries.by_hand` and `entries.paper`.
- [x] T017 [US2] Page `web/src/pages/Entry.vue`
  - How to read it, what came with it, folders that open one at a time so that hundreds of tracks stay usable at 360 px.

**Checkpoint**: Books in the layout and by hand are whole.

---

## Phase 5: User Story 3 - I listen and look without leaving (Priority: P1)

**Goal**: Tracks and videos play, PDFs open, everything downloads

**Independent Test**: On a phone and a computer, play, jump, open a PDF, download a tab and compare it.

- [x] T018 [US3] `GET /library/files/{id}/content` in `api/openapi.yaml` and `internal/httpapi/library_files.go`
  - research.md, decision 6: ranges, the list of types, attachment for the rest, the policy of the answer, the extended write deadline, file names of any script (FR-022 to FR-024). A missing file is a `404` with a code of its own.
- [x] T019 [US3] Player in `web/src/components/library/MediaPlayer.vue` and `web/src/pages/Entry.vue`
  - research.md, decision 7: one at a time, nothing starts by itself afterwards, the next track one press away; what the browser cannot play says so and offers the download. A tab, track, video or document can be opened from the results directly.

**Checkpoint**: The minimum is usable for everything but e-books, PDF titles and Calibre.

---

## Phase 6: E-books, PDFs and Calibre (completes User Stories 1 and 2, P1)

**Purpose**: What needs the module `ebook`

**⚠️ DEPENDENCY**: `github.com/Toshik1978/ebook` v0.1 is released. Until then the phases 7 to 9 can go first

- [x] T020 [US1] Adapter in `internal/library/facts/ebook.go`, `go.mod` and `.golangci.yml`
  - Title, author, description and cover of e-books and PDFs. Kinds of errors as data-model.md `files.facts_state` needs them, never their text. Only this package may import the module (`depguard`).
- [x] T021 [US1] Calibre in `internal/library/calibre.go`, `internal/library/read.go`, `internal/httpapi/admin_libraries.go` and `web/src/pages/admin/Libraries.vue`
  - FR-004: connect with a tag chosen from those of the library (`libraries.tag`), books by data-model.md `entries.calibre_uuid`, skipped while `libraries.fingerprint` is the same. A database that is busy or gone keeps the last good state.
- [x] T022 [US2] Joining of equal books and covers in `internal/library/join.go`, `internal/httpapi/library.go` and `web/src/pages/Entry.vue`
  - Step 4 of data-model.md "Reading" (research.md, decision 8), only within one owner; `GET /library/entries/{id}/cover` checks the type of the image itself.

**Checkpoint**: Both cases that lead the feature work: the e-book with its disc, and the paper book with its tracks.

---

## Phase 7: User Story 4 - I correct what was filed wrongly (Priority: P2)

**Goal**: To sort, and corrections that last

**Independent Test**: Sort a folder outside the layout in each way, undo it, read again.

- [x] T023 [US4] Placements and corrections in `internal/library/placements.go`, `internal/library/entries.go`, `api/openapi.yaml` and `internal/httpapi/library.go`
  - The operations for `unsorted`, `placements` and `PATCH` and `DELETE` of an entry (FR-015, FR-016), with data-model.md `placements.choice` and the `own_` fields of `entries`. Entries of different owners are never joined.
- [x] T024 [US4] Page `web/src/pages/ToSort.vue` and the corrections in `web/src/pages/Entry.vue`
  - One item per folder with what lies in it, its choices and undo; the number in the navigation. A correction shows what the files say and can go back to it.

**Checkpoint**: A folder that follows no layout can be put in order.

---

## Phase 8: User Story 5 - The Library follows my folders (Priority: P2)

**Goal**: Renaming and tidying up lose nothing

**Independent Test**: Rename, move, delete and add files, and take the whole folder away.

- [x] T025 [US5] Renamed files and folders in `internal/library/scan/match.go` and `internal/library/read.go`
  - Matching by an identity that is unique on both sides (research.md, decision 3); a placement follows its folder (data-model.md "placements"); a changed file in its place keeps its entry (FR-008).
- [x] T026 [US5] Missing and unreachable in `web/src/pages/Entry.vue`, `web/src/pages/Library.vue` and `web/src/pages/admin/Libraries.vue`
  - `files.missing_since` with the last place, removing such an entry, the state with the last good reading (FR-009).

**Checkpoint**: SC-007 holds in a test that reorganises a folder.

---

## Phase 9: User Story 6 - Everybody on the instance gets a shared library (Priority: P3)

**Goal**: One library for all users, on the administrator's responsibility

**Independent Test**: Share, look at it as two other users, stop sharing.

- [x] T027 [US6] Sharing in `internal/library/libraries.go`, `api/openapi.yaml`, `internal/httpapi/admin_libraries.go` and `web/src/pages/admin/Libraries.vue`
  - The warning, the confirmation and its record (FR-026) with data-model.md `libraries.shared_by` and `libraries.shared_at`; back to one user; security events.
  - A change of audience files the library anew (data-model.md "libraries"); a test joins a private file and a correction to a book of the library, shares it, and finds neither as another user.
- [x] T028 [US6] Shared entries in `internal/library/`, `web/src/pages/Library.vue`, `web/src/pages/Entry.vue` and `web/src/pages/ToSort.vue`
  - Marked as shared; only administrators correct and sort them (FR-016); gone for others at once when sharing ends.

**Checkpoint**: All stories work.

---

## Phase 10: Polish & Cross-Cutting Concerns

- [x] T029 [P] Export in `internal/export/export.go` and `docs/DATA-EXPORT.md`: `library.json` of data-model.md "Export" (FR-028); the deletion of an account leaves the folder as it was
- [x] T030 [P] `docs/LIBRARY.md`: the recommended layout with an example, connecting, Calibre, sharing and its responsibility; `docs/DEPLOYMENT.md` with the read-only mount; `docs/README.md` and `scripts/test-docs.sh` know the new document
- [x] T031 End-to-end tests in `web/e2e/library.spec.ts` with a library that the run generates: find, open, play, sort, share; the checks of every page at 360 px and in both themes; the folder is byte for byte the same afterwards (SC-006)
- [x] T032 Measure SC-003 and SC-004 on 10,000 generated files, and note the figures in `specs/003-library/research.md`
- [x] T033 Close the feature: `quickstart.md` by hand, with the times of SC-001 and SC-002, the item out of `docs/ROADMAP.md`, `docs/ARCHITECTURE.md`, `README.md`, then `task check` and `task test:e2e`

---

## Dependencies & Execution Order

- Phase 1, then phase 2, then the stories. T003 needs nothing of T002; T006 needs both. T007 needs T004 to T006.
- US1 (phase 3) comes first. US2 needs its page and routes, US3 the page of US2.
- Phase 6 needs phases 3 to 5 and the release of `ebook` v0.1.
- US4 and US5 need US2; T025 follows placements through T023. US6 needs US4 for who may correct.
- T031 to T033 need everything.

### Parallel opportunities

- T002 beside T001 and T003; T004 beside T005; T009 beside T010; T029 beside T030.

## Implementation Strategy

- **Minimum**: phases 1 to 3: everything can be found by name, tabs and tracks by title and artist.
- **What the feature is for**: phases 4 to 6. Then US4 to US6, each usable by itself.
- If `ebook` is not released when phase 5 ends, go on with phases 7 to 9 and come back to phase 6.

## Phase 11: Convergence

- [x] T034 Say on the page that a file is missing, or that its folder is out of reach, when a PDF or a download is pressed and the server answers `file_missing`, in `web/src/components/library/FileControls.vue` per spec: Edge Cases, "A file disappears between the search and the tap" (partial)
- [x] T035 State in `specs/003-library/spec.md` and `docs/LIBRARY.md` that a typing error is forgiven in titles, persons and names of files, but not in a word that only a description has per FR-019 (partial)

# Tasks: Songs

**Input**: Design documents from `/specs/004-songs/`

**Prerequisites**: plan.md, spec.md, research.md, data-model.md, contracts/, quickstart.md

**Tests**: There are no separate test tasks. Every task is implemented test-first: write its tests, see them fail for the
expected reason, then write the code (constitution, principle I).

**Organization**: Tasks are grouped by user story. The app works and looks whole after every task.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: can run in parallel (different files, no dependency on an unfinished task)
- **[Story]**: the user story of spec.md that the task belongs to

## Rules for every task

- Only the code of T015 writes into a folder of a library, and only what contracts/README.md "Adding a file" lists (FR-020).
  Tests make their own folders and files; no real name, title or file goes into the repository.
- Every new path to data has a test in which another user reaches nothing and learns nothing (FR-001, SC-007).
- Titles, artists, addresses and names of files, and the texts of errors about them, are not logged (FR-026). The tests of a
  handler look for a name of their fixture in the captured log.
- An operation is in `api/openapi.yaml`, with its access class, before its handler; `task generate` follows.
- Pages follow `docs/DESIGN.md`: 360 px, 44 px, keyboard, both themes. The kinds of material have their colours there.
- A task changes the documents that it makes untrue.

---

## Phase 1: Setup

**Purpose**: The rule and the tables

- [x] T001 Amendment 1.3.0 in `.specify/memory/constitution.md`, by `/speckit-constitution`
  - The change of research.md, section 9, with version, date and reason.
- [x] T002 Migration `internal/store/migrations/00005_songs.sql` and queries `internal/store/queries/songs.sql`
  - The tables `songs`, `song_entries`, `song_links` and `search_site_lists` of data-model.md, their cascades and generated columns, and `libraries.accepts_files`. The kinds of security events of contracts/README.md.
  - Checks and keys as data-model.md defines them: `libraries.accepts_files`, `songs.name_key`, `song_entries.song_id` with `song_entries.entry_id`, `song_links.kind`, `search_site_lists.user_id`.

**Checkpoint**: `task test:go` passes with the new schema.

---

## Phase 2: Foundational

**Purpose**: Songs that are there by themselves. Every story needs them

**⚠️ CRITICAL**: No user story can begin until this phase is complete

- [x] T003 [P] The place of a song in `internal/library/layout/layout.go`
  - From a path to artist and title, or none (research.md, section 2), used by the filing that is there, too; a file directly in `Songs` has a title only.
- [x] T004 [P] Following the files in `internal/songs/follow/`
  - The pure function of data-model.md "Following the files": its input, the four rules in their order, and that its own result changes nothing. Tables of cases: a renamed folder, a corrected song, two spellings, a detached and a deleted one, a file that moved to another song.
- [x] T005 Songs that are stored in `internal/songs/songs.go`
  - Applies T004 as research.md, section 1, says: without a difference nothing is written, with one under a lock for the user; two requests at once make no song twice. `songs.place_title` and `songs.place_artist` of data-model.md. A test for each cause: a reading, a decision, a disconnected library, another audience, a shared library seen by a new user (FR-002, FR-003, FR-006).

**Checkpoint**: A folder in the layout gives its songs, and nothing else does (SC-004).

---

## Phase 3: User Story 1 - I get from a title to my tab (Priority: P1) 🎯 MVP

**Goal**: From the start of the app to the tab, for songs that are in the layout

**Independent Test**: Connect a folder with made-up songs, type the title of one, download its tab and play its track.

- [ ] T006 [US1] Finding songs in `internal/songs/search.go`, `internal/library/search.go`, `internal/store/queries/library.sql` and `api/openapi.yaml` with `internal/httpapi/songs.go`
  - `GET /api/v1/songs`, with and without `q`, and `GET /api/v1/songs/recent` (FR-008, FR-009, FR-010). `songs.search` of data-model.md; the words are those of the Library, whose known words include songs (research.md, section 3).
- [ ] T007 [US1] The song in `internal/songs/song.go`, `internal/library/search.go` and `internal/httpapi/songs.go`
  - `GET /api/v1/songs/{id}` as contracts/README.md "A song" has it, without `add_to`; `songs.opened_at` of data-model.md. The Library describes entries by their IDs for it. Entries that are set aside or out of sight are in no answer.
- [ ] T008 [US1] The start page in `web/src/pages/Songs.vue`, `web/src/components/songs/SongRow.vue` and `web/src/router.ts`
  - FR-007, FR-008 and the first two parts of FR-009: songs, then results of the Library without those of the songs shown. `GET /api/v1/library/entries` gets `songs`. Songs is the first section; a user without any song is led to the layout and to "Library".
- [ ] T009 [US1] The page of a song in `web/src/pages/Song.vue`
  - FR-011 and what is missing (FR-012), with the player, files and unreachable libraries of the Library. `docs/DESIGN.md` "The page of a song" follows, and the sample page goes where this one replaces it.

**Checkpoint**: Story 1 works on a phone and a computer.

---

## Phase 4: User Story 2 - What I do not have is one tap away (Priority: P1)

**Goal**: Songs without files, links, and the sites where the user searches

**Independent Test**: Type a title that nobody has, open a site, create the song, add a link and open it.

- [ ] T010 [US2] New songs and links in `internal/songs/songs.go`, `internal/songs/links.go`, `api/openapi.yaml` and `internal/httpapi/songs.go`
  - `POST /api/v1/songs` with data-model.md `songs.title` and `songs.artist` and its "New song"; the operations of links with `song_links.url`, `song_links.kind` and `song_links.name` of data-model.md and their number (FR-004, FR-013, FR-014).
- [ ] T011 [P] [US2] Search sites in `internal/songs/sites.go`, `api/openapi.yaml` and `internal/httpapi/search_sites.go`
  - The list of the start (research.md, section 8) and `search_site_lists.sites` of data-model.md (FR-015).
- [ ] T012 [US2] The settings page in `web/src/pages/settings/SearchSites.vue`
  - Adding, changing, ordering by buttons, removing, and back to the start.
- [ ] T013 [US2] Links and sites on the pages in `web/src/pages/Songs.vue`, `web/src/pages/Song.vue` and `web/src/components/songs/`
  - The buttons of the sites with `{query}` and `{kind}` filled in, below the results and at what is missing; "New song"; "Add a link", changing and deleting it. They open as contracts/README.md "Pages" says (FR-014, FR-016). A test that no request of the service or the page goes to a site.

**Checkpoint**: SC-002 holds.

---

## Phase 5: User Story 3 - A new file goes straight to its song (Priority: P1)

**Goal**: From any device into the user's own folder

**Independent Test**: Allow adding for a folder, add a tab from a phone, look at the folder on the server.

- [ ] T014 [P] [US3] Safe names in `internal/library/layout/names.go`
  - The names of folders and files of data-model.md "Adding a file", and the next name when one is taken; a pure function. No result leads to another folder, is ignored by a reading, or changes the kind of the file.
- [ ] T015 [US3] Writing a new file in `internal/library/scan/write.go`
  - The steps, rights, refused links and left-over files of research.md, section 4 (FR-019, FR-020, FR-021). Tests: a taken name, one that is taken at the last moment, an interruption at each step, a folder without the right to write, and that every other file is byte for byte what it was (SC-006).
- [ ] T016 [US3] Allowing it in `internal/library/libraries.go`, `internal/library/audience.go`, `internal/library/read.go`, `api/openapi.yaml`, `internal/httpapi/admin_libraries.go` and `web/src/pages/admin/Libraries.vue`
  - `libraries.accepts_files` of data-model.md and contracts/README.md "Allowing files to be added": the text before it, the trial, the refusals and the security events (FR-017, FR-024). A reading removes left-over files of such a library only.
- [ ] T017 [US3] Adding in `internal/library/add.go`, `internal/songs/files.go`, `api/openapi.yaml`, `internal/httpapi/songs_files.go`, `internal/httpapi/middleware.go` and `internal/httpapi/validation.go`
  - `POST /api/v1/songs/{id}/files` as contracts/README.md "Adding a file" and research.md, sections 5 and 6, have it (FR-018, FR-022, FR-023); `add_to` in the list and the song. Tests: a reading at the same time, a slow client, a body above the limit with and without a stated length, a request from another site, and that every other operation keeps its limit and its rule about JSON.
- [ ] T018 [US3] What a file says in `internal/songs/files.go` and `internal/httpapi/songs_files.go`
  - `POST /api/v1/songs/file-facts` (research.md, section 7).
- [ ] T019 [US3] "Add a file" in `web/src/components/songs/AddFile.vue`, `web/src/pages/Song.vue` and `web/src/pages/Songs.vue`
  - On the page of a song, and on the start page with title and artist to check (FR-028); progress, cancelling, each refusal in words, a choice of the library when there are several. Not offered without such a library.

**Checkpoint**: SC-003 holds; the folder has the file and nothing else new.

---

## Phase 6: User Story 4 - I put songs together myself (Priority: P2)

**Goal**: What the layout does not find, and what is wrong

**Independent Test**: Make a song of a tab from a pack, attach it to a second one, correct a title, read the folder again.

- [ ] T020 [US4] Changing songs in `internal/songs/songs.go`, `internal/songs/entries.go`, `api/openapi.yaml` and `internal/httpapi/songs.go`
  - `PATCH` and `DELETE` of a song, attaching and detaching, by data-model.md "Changes by the user" with `songs.corrected`, `songs.deleted`, `song_entries.automatic`, `song_entries.detached` and `song_entries.note` (FR-004, FR-005). Each of them outlives a reading (FR-006).
- [ ] T021 [US4] On the page of a song in `web/src/pages/Song.vue` and `web/src/components/songs/`
  - Correcting title and artist, with a way to the other song when the name is taken; "Add from the Library" with the picker that is there; note, detaching with undo, deleting with a question that says what stays.
- [ ] T022 [US4] In the Library in `web/src/pages/Entry.vue`, `web/src/pages/Songs.vue` and `web/src/components/songs/`
  - "Make it a song" and "Add to a song", and the songs that an entry has; `GET /api/v1/library/entries/{id}` gets `songs`.

**Checkpoint**: All stories work.

---

## Phase 7: Polish & Cross-Cutting Concerns

- [ ] T023 [P] Export in `internal/export/songs.go` and `docs/DATA-EXPORT.md`: `songs.json` with songs, attachments, notes, links and search sites, and `accepts_files` in `library.json` (FR-025); the deletion of an account leaves added files in the folder
- [ ] T024 [P] Documents (FR-027): new `docs/SONGS.md`; `docs/LIBRARY.md`, `docs/DEPLOYMENT.md` (a mount to write to, the rights, a file system with hard links, `.tonesmith-*` for programs that sync), `docs/SECURITY.md`, `docs/THREAT-MODEL.md`, `docs/README.md`, wherever they say that ToneSmith never writes to a folder
- [ ] T025 End-to-end tests in `web/e2e/songs.spec.ts` with a library that the run generates: find, open, link, add a file, make a song; the checks of every page at 360 px and in both themes; what was in the folder is byte for byte the same (SC-006)
- [ ] T026 Measure SC-005 with 2,000 songs and 10,000 generated files, and note the figures in `specs/004-songs/research.md`
- [ ] T027 Close the feature: `quickstart.md` by hand, with the times of SC-001 to SC-003, the item out of `docs/ROADMAP.md`, `docs/ARCHITECTURE.md`, `README.md` with its screenshots, then `task check`, `task test:e2e` and `task sonar`

---

## Dependencies & Execution Order

- Phase 1, then phase 2, then the stories. T005 needs T002 to T004.
- US1 comes first; US2 and US3 need its pages. US3 needs T010 for a new song on the start page. US4 needs US1 and US2.
- T015 needs T014; T016 needs T015; T017 needs T016.
- T025 to T027 need everything.

### Parallel opportunities

- T003 beside T004; T011 beside T010; T014 beside anything in phase 4; T023 beside T024.

## Implementation Strategy

- **Minimum**: phases 1 to 3: the songs of the layout are there, found and opened.
- **What the feature is for**: phases 4 and 5. Then US4.

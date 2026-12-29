# Tasks: Design system and navigation

**Input**: Design documents from `/specs/002-design-system/`

**Prerequisites**: plan.md, spec.md, research.md, data-model.md, quickstart.md

**Tests**: There are no separate test tasks. Every task is implemented test-first: write its tests, see them fail for
the expected reason, then write the code (constitution, principle I).

**Organization**: Tasks are grouped by user story. The app works and looks whole after every task.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: can run in parallel (different files, no dependency on an unfinished task)
- **[Story]**: the user story of spec.md that the task belongs to

## Rules for every task

- A task that moves a page or a component to the new look changes classes only: elements, refs, directives, attributes,
  texts and requests stay (FR-014). Its present tests pass without a change of what they assert about behaviour.
- Where a present test names a class of the former look, it is first changed to a role or to a `data-` hook and seen to
  pass on the old markup. The hook of the box of a dialog is `data-dialog-box`.
- An element has either classes of DaisyUI or the new recipes, never both. A file that a task has moved has no class of
  DaisyUI left.
- Every control is at least 44 px high and shows the focus (FR-015). No shadow, no gradient (FR-008).
- The task changes the parts of `docs/DESIGN.md` that it makes untrue, and `NOTICE` for what it copies or adds.
- After the task: its unit tests, `task web:lint` and `task web:build`; for a page also the end-to-end specs that open
  it.

---

## Phase 1: Setup

**Purpose**: The font and the colours, so that the whole app changes at once while no page has changed

- [x] T001 Theme tokens in `web/src/style.css`, checked by `web/src/themes.test.ts`
  - All colour tokens of `data-model.md` "Theme tokens", each once as `light-dark()` in `@theme static`, with the names `--color-*`; `color-scheme` follows the device or `data-theme` (research.md, decision 3).
  - The test reads both values of each token and holds "Rules that tests hold" of `data-model.md`; a failure names the pair and the theme (FR-020). It also checks that all kinds have their three tokens (FR-010) and that no two fills of kinds are closer than 10 in OKLab times 100 (FR-012; research.md, decision 5).
  - The two theme blocks of DaisyUI go. Its colour names become references to the new tokens in one marked block, which T022 removes.
  - `web/index.html`: the two `theme-color` values are those of `background`. The page itself has the colours `background` and `foreground`.
- [x] T002 Libre Franklin in `web/package.json`, `web/src/main.ts`, `web/src/style.css` and `NOTICE`
  - `@fontsource-variable/libre-franklin`, normal style, all its character sets; `font-sans` of `data-model.md` "Shapes and type" with the fonts of the device behind it (FR-009).
  - `web/vite.config.ts` never turns a font into a `data:` address; a unit test of that setting holds it (research.md, decision 4).
  - `NOTICE` gets the source and the text of the OFL 1.1.

**Checkpoint**: Every page has the new colours and the font; `task web:test` passes.

---

## Phase 2: Foundational

**Purpose**: The recipes that every page uses

**⚠️ CRITICAL**: No user story can begin until this phase is complete

- [x] T003 Button recipe in `web/src/components/ui/button.ts`, with `class-variance-authority` in `web/package.json`
  - Variants: default, destructive, outline, ghost, link. Sizes: default and icon, both 44 px high. Restyled from the button of shadcn-vue (MIT, in `NOTICE`).
  - An unavailable button (`disabled`, and `aria-disabled` of `v-unavailable`) looks the same in both cases; with `aria-disabled` it still takes the press, as `web/src/directives/unavailable.ts` needs.
- [x] T004 [P] Alert and badge recipes in `web/src/components/ui/alert.ts` and `web/src/components/ui/badge.ts`
  - Alert: destructive, warning, success, info; a pale ground, a border and dark text, never a filled block (FR-012; research.md, decision 5). Badge: neutral and accent.
- [x] T005 [P] Field recipes in `web/src/components/ui/field.ts`
  - For the native `input`, `textarea`, `select`, file input, checkbox and radio; `aria-invalid` shows the destructive border. The `.fields` grid of `web/src/style.css` stays.
- [x] T006 Base type in `web/src/style.css`: page, section and sub-section title, label and secondary text as in `data-model.md` "Shapes and type"
  - As few classes as pages need, usable on any heading level, as the settings start one level lower. Long words break.

**Checkpoint**: The recipes have tests; no page uses them yet.

---

## Phase 3: User Story 1 - Everything I do today still works, in the new look (Priority: P1) 🎯 MVP

**Goal**: Every page and shared component of the accounts has the new look and behaves as before.

**Independent Test**: `task test:e2e` passes with its assertions about behaviour unchanged; every page looks new in
both themes.

- [x] T007 [US1] Dialogs in `web/src/components/ConfirmDialog.vue` and `web/src/components/DetailDialog.vue`
  - `useModalDialog` stays as it is. The hook `data-dialog-box` replaces `.modal-box` in the unit tests and in `web/e2e/components.spec.ts`, `security.spec.ts` and `shell.spec.ts`. A dialog fits 360 px and scrolls inside.
- [x] T008 [P] [US1] Toasts in `web/src/components/ToastHost.vue`
  - `useToasts`, the live regions and the focus stay. The toasts look like alerts.
- [x] T009 [P] [US1] Shared states in `web/src/components/EmptyState.vue`, `LoadFailure.vue`, `LoadingMessage.vue`, `AccessNotice.vue`, `AccountDeleted.vue` and `web/src/pages/NotFound.vue`
- [x] T010 [US1] Top bar and menu in `web/src/components/TopBar.vue`, `ThemePicker.vue` and `AppShell.vue`
  - `useMenu` stays. The menu keeps everything FR-005 lists, also without Sign out. A long name is cut and does not widen the page.
- [x] T011 [US1] Signed-out pages in `web/src/pages/SignIn.vue`, `web/src/pages/LinkComplete.vue`, `web/src/components/ProviderLinks.vue` and `web/src/components/CodeStep.vue`
- [x] T012 [US1] Settings frame and account in `web/src/pages/settings/SettingsLayout.vue`, `web/src/pages/settings/Account.vue`, `web/src/components/AccountExport.vue` and `web/src/components/AccountDeletion.vue`
  - The navigation of the settings marks the current page by more than colour.
- [x] T013 [US1] Security, identities and sessions in `web/src/pages/settings/Security.vue`, `Identities.vue`, `Sessions.vue`, `web/src/components/security/*.vue`, `web/src/components/SignInAgain.vue` and `web/src/components/RecentSignInHint.vue`
- [x] T014 [US1] Administration in `web/src/pages/admin/*.vue` and `web/src/components/admin/*.vue`
  - Lists, the table of the security events, dialogs of a user and of a provider, links shown once.

**Checkpoint**: No page or component but the harness has a class of DaisyUI; the end-to-end tests pass.

---

## Phase 4: User Story 2 - I always know where I am and how to get elsewhere (Priority: P1)

**Goal**: One navigation for the sections, in the top bar or at the bottom of a narrow window.

**Independent Test**: On the harness page with four sections, reach each by mouse, touch and keyboard at 360 and 1280
px; in the app, Songs is marked on the start page and no bottom bar shows.

- [x] T015 [US2] Sections from the router in `web/src/router.ts` and `web/src/composables/useSections.ts`
  - `Section.label` and `Section.icon` as `data-model.md` "Section" defines them, in `meta.section`; the order and who sees them as it says there (FR-002, FR-004). Only the start page has one: Songs. `@lucide/vue` is added for its icon.
- [x] T016 [US2] Navigation in `web/src/components/SectionNav.vue`, `TopBar.vue`, `AppShell.vue` and `web/src/style.css`
  - One `<nav aria-label="Main">` that CSS moves to the bottom below `md`; no bottom bar with fewer than two sections; the current one has `aria-current="page"` and a mark that is not only colour (FR-001, FR-003, FR-006; research.md, decision 6).
  - The token `bottom-bar` of `data-model.md` "Shapes and type" gives its height to the padding of the main area, to `scroll-padding-bottom` and to the toasts; `env(safe-area-inset-bottom)` is added (FR-021).
- [x] T017 [US2] Harness page `web/src/pages/dev/NavigationHarness.vue` at `/__harness/navigation` in `web/src/router.ts`, tested in `web/e2e/components.spec.ts`
  - Four sections, a long page with a field at its end, and a button that shows a toast. At 360 by 800, 800 by 360 and 1280 by 800, in both themes: names not cut, nothing sideways, axe clean; the end of the page, the focused field and the toast are clear of the bar. Also at 360 px with the text at 200 %.
- [x] T018 [US2] Start page in `web/src/pages/StartPage.vue`
  - Says that there are no songs yet and offers no action (FR-007). `web/e2e/shell.spec.ts` expects its new heading, Songs marked on `/`, no section marked in the settings, and none for a visitor.

**Checkpoint**: User stories 1 and 2 work together.

---

## Phase 5: User Story 3 - It looks right in the light and in the dark (Priority: P2)

**Goal**: Both themes are complete, and nobody loses their choice.

**Independent Test**: `web/e2e/shell.spec.ts` in both themes, and the switch of the device with System chosen.

- [x] T019 [US3] Theme behaviour in the browser in `web/e2e/shell.spec.ts`, with corrections in `web/src/style.css` and `web/src/composables/useTheme.ts` where it fails
  - A choice stored as today still holds, System follows a change of the device while the page is open, and with dark stored on a light device the first paint of a slow load is dark (FR-013). Each case is first seen to fail with the theme rules taken out.

**Checkpoint**: Both themes are proven on every page.

---

## Phase 6: User Story 4 - The next feature can be built without inventing a look (Priority: P2)

**Goal**: The guide describes the app as it is and the rules that the next features need.

**Independent Test**: Lay out the song page of the roadmap from the guide alone (SC-008); the sample page passes the
checks of a real page.

- [x] T020 [US4] Sample song page `web/src/pages/dev/SampleSongPage.vue` at `/__harness/song` in `web/src/router.ts`, tested in `web/e2e/components.spec.ts`
  - Made-up data only: a filled block of each of the six kinds with its name, a dashed outline with its one action, a row of dials with their values below, a list of files to sort with long names, and an error and a warning beside a track and a book (FR-011, FR-012, FR-019, FR-022).
  - At 360 and 1280 px in both themes: nothing sideways, long names break, controls 44 px high, focus visible, axe clean. The markup stays in this file; no shared component is made of it. Its comment says which later feature replaces which part.
- [x] T021 [US4] Rewrite `docs/DESIGN.md`
  - Colours of both themes, type, spacing, navigation, every shared component, icons, and the checklist for a new page (FR-018). The rules for later features, marked as not used yet and as the sample page of T020 shows them: filled block, dashed outline with its one action, knob as a dial with its value below, kind colour always with the name of the kind (FR-011, FR-019).
  - The end-to-end checklist names what exists after this feature. `.claude/rules/web.md` still fits. `scripts/test-docs.sh` passes.

**Checkpoint**: The guide and the app agree.

---

## Phase 7: Polish & Cross-Cutting Concerns

- [ ] T022 Remove DaisyUI from `web/package.json`, `web/src/style.css`, `web/src/pages/dev/DialogHarness.vue`, `web/e2e/helpers.ts` and the comments that name it
  - The block of references of T001, the overrides of its components and the workaround `daisyImages` go. A unit test fails when a Vue file uses one of its component classes, such as `btn` (FR-017).
- [ ] T023 Requests, policy and size in `web/e2e/shell.spec.ts`
  - Each screen makes no request to another origin and causes no violation of the Content-Security-Policy (FR-016, SC-005). The size of the sign-in page is measured as `quickstart.md` "Size" says and written in the last commit message (SC-007).
- [ ] T024 Close the feature: `quickstart.md` by hand, on a phone too, item 1 out of `docs/ROADMAP.md`, `docs/ARCHITECTURE.md` where it describes the web app, then `task check`

---

## Dependencies & Execution Order

- Phase 1 and Phase 2 come first. T003 needs T001; T004 and T005 need T003, which adds the dependency.
- **US1** needs Phase 2. T007 comes before the pages, as they open dialogs.
- **US2** needs T008 and T010, as it extends the top bar and moves the toasts.
- **US3** needs US1 and US2, so that every page is there to check.
- **US4** needs US1 and US2. The earlier tasks have corrected the guide piece by piece; T021 makes it one
  text, after T020 has shown that its rules for later features work.
- T022 needs every page moved. T023 and T024 are last.

## Parallel Opportunities

Few, as most tasks share `web/src/style.css` and `docs/DESIGN.md`:

- T004 and T005 after T003.
- T008 and T009 beside T007.

## Implementation Strategy

1. **Phases 1 and 2**: the app has the new colours and the font, and still works.
2. **US1 (MVP)**: every page has the new look. The app could be released here.
3. **US2**: the navigation, ready for the second section.
4. **US3 and US4**: the proof of both themes, and the guide.
5. **Polish**: DaisyUI goes, the last checks run.

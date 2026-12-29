# Implementation Plan: Design system and navigation

**Branch**: `002-design-system` | **Date**: 2026-12-29 | **Spec**: [spec.md](./spec.md)

## Summary

The web app gets its own look and one navigation, and the account pages move to it without a change in what they do.
The colours, the type and the shapes become theme tokens with the names that shadcn-vue uses. The classes of DaisyUI
are replaced by a small set of recipes taken from shadcn-vue and restyled, on native elements. DaisyUI is removed at
the end. The sections stand in the top bar, and in a narrow window at the bottom of the screen. The service and its API
do not change.

## Technical Context

**Language/Version**: TypeScript 6.0, Vue 3.5 (Node 26 for the tools). No Go change.

**Primary Dependencies**: Tailwind CSS 4 (stays). Added: `class-variance-authority` (recipes), `@lucide/vue` (icons),
`@fontsource-variable/libre-franklin` (font files). Removed: `daisyui`. Reka UI comes with the first component that
needs its behaviour, which this feature has none of ([research.md](./research.md), decision 2).

**Storage**: None new. The theme choice stays in local storage under `tonesmith.theme` with its present values.

**Testing**: Vitest in jsdom next to the code; Playwright with axe in `web/e2e`; contrast computed in
`web/src/themes.test.ts`. Existing tests are the proof that behaviour is kept.

**Target Platform**: Current browsers on phone and desktop. `light-dark()` is compiled by Tailwind for older ones.

**Project Type**: Web application: Go service with an embedded Vue app.

**Performance Goals**: What the sign-in page loads grows by at most half (SC-007): from about 92 KB compressed (77 KB
script, 15 KB styles) to at most 138 KB, of which the font is about 30 KB.

**Constraints**: The Content-Security-Policy is unchanged (`style-src 'self'`, `font-src 'self'`): no injected style,
no `data:` font. 360 px, 44 px controls, 4.5:1, axe-clean in both themes.

**Scale/Scope**: 33 Vue files use DaisyUI classes (96 buttons, 66 alerts, 20 fields, 2 dialogs, 1 menu, 1 table). About
a dozen test lines name such a class.

## Constitution Check

*GATE: passed before Phase 0, checked again after Phase 1.*

| Principle | How the plan meets it |
|---|---|
| I. Test-first | New behaviour (navigation, tokens, recipes, space for the bar) starts with a failing test. For a page that only changes its look, its present tests stay as they are and must pass; where a test names a class of the former look, it is first changed to a stable hook (`data-dialog-box`, a role) and seen to pass on the old markup. |
| II. Rights | Libre Franklin is under the OFL 1.1 and is recorded in `NOTICE` with its source, as is the shadcn-vue code that is copied (MIT). |
| III, IV. Library, multi-user | No user data is touched. |
| V. Public repository | No secret, no real person, no private address in fixtures or documents. The security policy is not loosened. |
| VI. Thin web UI | No business rule and no API change. |
| VII. Integrations | None. Nothing loads from another site. |
| VIII. Simplicity | Native elements with class recipes instead of wrapper components; Reka UI only when needed; the tested dialog, menu and toast code stays. Each new dependency is justified in research.md. |
| IX. Observable | Not affected. |

Licences: `class-variance-authority` Apache-2.0, `@lucide/vue` ISC, Libre Franklin OFL-1.1. All are compatible with
MIT.

After Phase 1: no violation, nothing in Complexity Tracking.

## Project Structure

### Documentation (this feature)

```text
specs/002-design-system/
├── spec.md
├── plan.md
├── research.md
├── data-model.md        # tokens, kinds, sections
├── quickstart.md
├── checklists/requirements.md
└── tasks.md             # by /speckit-tasks
```

There is no `contracts/`: the API does not change, and the app offers no interface to other programs.

### Source Code (repository root)

```text
web/
├── index.html                       # theme-color of the new grounds
├── package.json                     # dependencies
├── src/
│   ├── style.css                    # tokens, base styles, the space of the bottom bar
│   ├── themes.test.ts               # contrast of every pair, kinds included
│   ├── main.ts                      # the font
│   ├── router.ts                    # meta.section, the harness route
│   ├── components/
│   │   ├── AppShell.vue             # frame
│   │   ├── TopBar.vue               # product name, sections, account menu
│   │   ├── SectionNav.vue           # new: the sections, top or bottom
│   │   ├── ui/button.ts             # new: recipes, each with its test
│   │   ├── ui/alert.ts
│   │   ├── ui/badge.ts
│   │   ├── ui/field.ts              # input, textarea, select, file, checkbox, radio
│   │   └── ... (existing components, restyled)
│   ├── composables/useSections.ts   # new: the sections of the router that the user may see
│   └── pages/                       # restyled; dev/ gets NavigationHarness.vue, SampleSongPage.vue
└── e2e/                             # shell, components, helpers
docs/DESIGN.md                       # rewritten
docs/ROADMAP.md                      # item 1 leaves when done
NOTICE                               # font, shadcn-vue
```

**Structure Decision**: The present structure of `web/` stays. The recipes stand in `web/src/components/ui/`, the place
where shadcn-vue puts its components, so that a component copied later finds `button` there.

## Order of work

The app works and looks whole after every step, so each can be reviewed and committed.

1. **Tokens and font.** The new tokens replace the values of the two themes, and DaisyUI reads its colours from them.
   The whole app changes its colours and its type at once, while no page has changed.
2. **Recipes.** Buttons, alerts, badges and fields, with tests.
3. **Shared components and pages.** Dialogs, toasts, states, top bar and menu; then the signed-out pages, the settings
   and the administration. Each group is one step.
4. **Navigation.** The sections, the bottom bar with its harness page, the start page.
5. **Themes and guide.** Checks of both themes in the browser; a sample song page that exists only in development tries
   the rules for later features; `docs/DESIGN.md` becomes one text again.
6. **Clean-up.** DaisyUI and its workarounds go, and a test keeps its classes from coming back.

`docs/DESIGN.md` changes in the same commit as what it describes, in every step.

## Risks

| Risk | What is done |
|---|---|
| A page loses behaviour while its look changes | Native elements stay, with their refs, directives and attributes; only classes change. The unit and end-to-end tests of the accounts run after each group. |
| DaisyUI and the new styles fight while both exist | The recipes use utilities only and no class name of DaisyUI, and an element has either the one or the other. |
| A kind colour is taken for a status | Kinds are filled blocks; statuses are pale boxes with a border and words (research.md, decision 5). |
| The bottom bar hides content | One token holds its height; the main area, the scroll padding and the toasts use it, and an end-to-end test checks each. |
| The bar on a real phone behaves differently from a small window | Checked by hand on a phone before the feature is done (quickstart.md). |

---
paths:
  - "web/**/*.ts"
  - "web/**/*.vue"
---

# Web app (Vue 3, TypeScript)

- **UI work follows `docs/DESIGN.md`**: its colours, classes, components, patterns and words, and its checklist for a
  new page. A change that adds or alters a pattern updates it in the same commit.
- **The app holds no business rules.** It uses only the API of `api/openapi.yaml` through `web/src/api/client.ts`;
  the server decides and the app shows it (`docs/ARCHITECTURE.md`, "The web app"). It loads nothing from other sites.
- **`web/src/api/schema.d.ts` is generated** from `api/openapi.yaml` (`task generate:api`); never edit it. An API change
  starts in the contract (`docs/API.md`, "Changing the API").
- **A table, limit or sentence the server owns** and the app repeats is held to the Go file by a test.
- **Unit tests sit next to the code** (`*.test.ts`), run in jsdom and answer the API with `stubApi` of
  `web/src/testing/apiStub.ts`, never a real service.
- **Behaviour jsdom does not model** (dialogs, focus, the top layer) is tested in `web/e2e`, on a harness page under
  `web/src/pages/dev` when no end-to-end test of a feature page reaches it (`docs/DEVELOPMENT.md`).

Focused checks, from `web`: `npx vitest run <files>`, `npx eslint <files>`. `task web:build` type-checks with `vue-tsc`,
which Vitest does not.

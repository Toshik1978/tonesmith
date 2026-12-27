---
paths:
  - "**/*_test.go"
  - "web/**/*.test.ts"
  - "web/e2e/**"
  - "scripts/test-*.sh"
  - "scripts/*_test.sh"
---

# Tests

- **Test-first** (`.specify/memory/constitution.md`, principle I): the test is written, run and seen to fail for the
  expected reason before the code. A bug fix brings a test that fails without it.
- **Deterministic**: no wall clock, no network, no real external service, no dependence on order. Time and randomness
  come from `internal/clock` fakes (`docs/ARCHITECTURE.md`, "Testing seams").
- **Integrations are mocks or data**: interfaces of the domain are mocked with mockgen (`task generate:mocks`); adapters
  are tested with recorded answers, JSON files in `testdata/` (`docs/DEVELOPMENT.md`, "Test doubles"). Do not write a
  fake service. The two exceptions sign what they answer: the OpenID Connect provider in
  `internal/testutil/fakeoidc`, each token for one request, and the team of Cloudflare Access in
  `internal/testutil/fakeaccess`, each for a person and a time.
- **The database is a real PostgreSQL**: a database of its own per test, cloned from a migrated template by
  `internal/testutil`. No mocks of the store.
- **Data is synthetic**: made-up names, addresses on `example.com`, no real person.
- **End-to-end specs** import what they share from `web/e2e/helpers.ts`. A new spec runs with the serial specs until `web/e2e/playwright.config.ts`
  lists it as independent.

Which test command fits which change: the quality-gate skill.

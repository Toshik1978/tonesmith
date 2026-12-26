---
paths:
  - "internal/store/migrations/*.sql"
  - "internal/store/queries/*.sql"
---

# Migrations and queries

- **Until the first release a migration is corrected in place; from the first `v*` tag it is append-only.** No release
  has shipped while the repository has no `v*` tag, so edit the migration that is wrong instead of adding a correcting
  one, and recreate the development database afterwards (`task db:reset`, see `docs/DEVELOPMENT.md`). Once a `v*` tag
  exists an installation may have applied the migration and would never see the change: write the correction as a new
  migration. The `migrations-append.sh` hook refuses the edit of a committed migration from then on, and lets it through
  before.
- **A new migration** is the next five-digit number, an underscore and a name, with a `-- +goose Up` and a
  `-- +goose Down` section. Add its number to `wantApplied` in `internal/store/db_test.go`.
- **SQL files are ASCII only** (the `sql-ascii` pre-commit hook).
- **Every table carries its user** and is reached only through queries scoped to that user
  (`.specify/memory/constitution.md`, principle IV); duplicates the product forbids are refused by a constraint, not
  only by code.
- **A CHECK holds what the code cannot hold alone or relies on**, besides keys, cascades, uniqueness and NOT NULL:
  enumerations and states; invariants between the columns of one row; and the form of a value that safety or identity
  rests on (the length of a token hash or a digest, a path that cannot leave its folder). A limit of length, form or count of a value that the domain or the API contract
  checks is not repeated as a CHECK. A limit that only the database would hold is a gap: add it to the domain, on every
  write path, and leave it out of the schema.
- **Queries** are `.sql` files in `internal/store/queries` in the `-- name: Ping :one` form. After any change here run
  `task generate:sqlc` (or `task generate`) and commit `internal/store/dbq` with it.

Recorded decisions about the schema are in the `data-model.md` of the spec that owns the table; change it with the
migration.

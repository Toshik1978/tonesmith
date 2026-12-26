-- The first migration changes nothing: it gives goose and sqlc a schema to start from, so that the tooling works before
-- the first feature brings its tables. The first feature with tables adds 00002.

-- +goose Up
SELECT 1;

-- +goose Down
SELECT 1;

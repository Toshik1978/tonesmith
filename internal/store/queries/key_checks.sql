-- name: ListKeyChecks :many
-- ListKeyChecks returns every stored key check, in key ID order.
SELECT key_id, canary, created_at
FROM key_checks
ORDER BY key_id;

-- name: InsertKeyCheck :exec
-- InsertKeyCheck stores the canary of a key unless that key already has one: when several instances start at once,
-- the first canary wins and the others verify it.
INSERT INTO key_checks (key_id, canary, created_at)
VALUES ($1, $2, $3)
ON CONFLICT (key_id) DO NOTHING;

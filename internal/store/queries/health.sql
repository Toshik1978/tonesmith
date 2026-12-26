-- name: Ping :one
-- Ping runs the cheapest round trip to the database; the readiness check uses it.
SELECT 1::int4 AS ok;

-- name: InsertSecurityEvent :exec
-- InsertSecurityEvent appends one security event. Rows are never updated, but for their address.
INSERT INTO security_events (
    id, occurred_at, kind, actor_user_id, target_user_id, target_email, ip, correlation_id, detail
)
VALUES (
    @id, @occurred_at, @kind, sqlc.narg(actor_user_id), sqlc.narg(target_user_id),
    @target_email, @ip, @correlation_id, @detail
);

-- name: ListSecurityEvents :many
-- ListSecurityEvents returns the newest security events first, the first page of the list that administrators read.
-- The actor and the target are the addresses of the users that still exist, and the IDs of deleted ones too; an event about somebody without an account
-- carries their address in its own target_email. The index on (occurred_at, id) serves the order.
SELECT
    e.id, e.occurred_at, e.kind, e.actor_user_id, actor.email AS actor_email,
    e.target_user_id, target.email AS target_user_email, e.target_email,
    e.ip, e.correlation_id, e.detail
FROM security_events AS e
LEFT JOIN users AS actor ON actor.id = e.actor_user_id
LEFT JOIN users AS target ON target.id = e.target_user_id
ORDER BY e.occurred_at DESC, e.id DESC
LIMIT $1;

-- name: ListSecurityEventsAfter :many
-- ListSecurityEventsAfter returns the next page of that list: the events older than the position (occurred_at, id) of
-- the last event of the page before, newest first. The ID orders events of the same instant, so none is skipped or
-- repeated.
SELECT
    e.id, e.occurred_at, e.kind, e.actor_user_id, actor.email AS actor_email,
    e.target_user_id, target.email AS target_user_email, e.target_email,
    e.ip, e.correlation_id, e.detail
FROM security_events AS e
LEFT JOIN users AS actor ON actor.id = e.actor_user_id
LEFT JOIN users AS target ON target.id = e.target_user_id
WHERE (e.occurred_at, e.id) < (@after_occurred_at::timestamptz, @after_id::uuid)
ORDER BY e.occurred_at DESC, e.id DESC
LIMIT @page_size;

-- name: ListSecurityEventsAboutUser :many
-- ListSecurityEventsAboutUser returns every stored event that a user is the actor or the target of, oldest first,
-- including those that name them only by their address, from before they had an account; the caller gives the address
-- trimmed and lower-cased. It never returns an address, only whether an event names the user or anybody by one.
SELECT
    id, occurred_at, kind, actor_user_id, target_user_id,
    (target_email IS NOT NULL)::boolean AS has_target_email,
    coalesce(lower(btrim(target_email)) = sqlc.arg(email)::text, false)::boolean AS names_email,
    ip, correlation_id, detail
FROM security_events
WHERE actor_user_id = sqlc.arg(user_id)::uuid OR target_user_id = sqlc.arg(user_id)::uuid
    OR lower(btrim(target_email)) = sqlc.arg(email)::text
ORDER BY occurred_at, id;

-- name: DeleteSecurityEventsBefore :execrows
-- DeleteSecurityEventsBefore removes the events that occurred before the cutoff (now minus the retention), which the
-- occurred_at index serves. An event exactly at the cutoff stays.
DELETE FROM security_events WHERE occurred_at < @cutoff::timestamptz;

-- name: ForgetTargetEmail :exec
-- ForgetTargetEmail empties the address in every event that names a person by it, ignoring case and surrounding
-- spaces; the caller gives it trimmed and lower-cased. The events stay.
UPDATE security_events SET target_email = NULL WHERE lower(btrim(target_email)) = sqlc.arg(email)::text;

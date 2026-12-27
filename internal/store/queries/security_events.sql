-- name: InsertSecurityEvent :exec
-- InsertSecurityEvent appends one security event. Rows are never updated, but for their address.
INSERT INTO security_events (
    id, occurred_at, kind, actor_user_id, target_user_id, target_email, ip, correlation_id, detail
)
VALUES (
    @id, @occurred_at, @kind, sqlc.narg(actor_user_id), sqlc.narg(target_user_id),
    @target_email, @ip, @correlation_id, @detail
);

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

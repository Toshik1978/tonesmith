-- name: InsertSecurityEvent :exec
-- InsertSecurityEvent appends one security event. Rows are never updated, but for their address.
INSERT INTO security_events (
    id, occurred_at, kind, actor_user_id, target_user_id, target_email, ip, correlation_id, detail
)
VALUES (
    @id, @occurred_at, @kind, sqlc.narg(actor_user_id), sqlc.narg(target_user_id),
    @target_email, @ip, @correlation_id, @detail
);

-- name: DeleteSecurityEventsBefore :execrows
-- DeleteSecurityEventsBefore removes the events that occurred before the cutoff (now minus the retention), which the
-- occurred_at index serves. An event exactly at the cutoff stays.
DELETE FROM security_events WHERE occurred_at < @cutoff::timestamptz;

-- name: ForgetTargetEmail :exec
-- ForgetTargetEmail empties the address in every event that names a person by it. The events stay.
UPDATE security_events SET target_email = NULL WHERE target_email = sqlc.arg(email)::text;

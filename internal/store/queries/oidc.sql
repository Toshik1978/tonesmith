-- name: DeleteExpiredOidcFlows :execrows
-- DeleteExpiredOidcFlows removes the sign-in flows that are past their expiry at the given time. It skips those that
-- somebody else holds, instead of waiting for them or deadlocking over them.
DELETE FROM oidc_flows WHERE id IN (
    SELECT expired.id FROM oidc_flows AS expired
    WHERE expired.expires_at <= @now::timestamptz
    FOR UPDATE SKIP LOCKED
);

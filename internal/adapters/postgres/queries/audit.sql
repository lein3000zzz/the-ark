-- name: AddAuditEntry :exec
INSERT INTO audit_logs (
    actor_user_id, action, target_type, target_id, ip_address, via_cloudflare, via_tailnet, metadata
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: ListAuditEntries :many
-- Newest first. A before of 0 starts at the newest.
SELECT sqlc.embed(audit_logs),
       COALESCE(users.email, '')::text AS actor_email,
       COALESCE(users.display_name, '')::text AS actor_name
FROM audit_logs
LEFT JOIN users ON users.id = audit_logs.actor_user_id
WHERE @before::bigint = 0 OR audit_logs.id < @before::bigint
ORDER BY audit_logs.id DESC
LIMIT @max_entries;

-- The audit log of what an API token changed, per docs/adr/0004. Both
-- queries run inside the WithUser transaction of the change itself, so a
-- change and its row commit or roll back together. The table has no
-- update query, and a trigger refuses an UPDATE from any role.

-- name: CreateMCPAuditEntry :one
INSERT INTO mcp_audit_log (user_id, token_id, action, subject_id)
VALUES ($1, $2, $3, $4)
RETURNING id, user_id, token_id, action, subject_id, created_at;

-- name: ListMCPAuditEntries :many
SELECT id, user_id, token_id, action, subject_id, created_at
FROM mcp_audit_log
WHERE user_id = NULLIF(current_setting('app.user_id', true), '')::uuid
ORDER BY created_at, id;

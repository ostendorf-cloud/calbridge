-- SPDX-License-Identifier: Elastic-2.0

-- The audit trail is append only: this file has no update and no delete. The one exception is the
-- purge of retention.sql (decision 0008).

-- name: InsertAuditEvent :exec
INSERT INTO audit_events (id, organization_id, actor_account_id, action, subject_type, subject_id, other_organization_id, at)
VALUES (@id, @organization_id, @actor_account_id, @action, @subject_type, @subject_id, @other_organization_id, @at);

-- One side reads its own rows, the newest first. The actor shows only when the actor is a member
-- of this organization, so a side never learns the account of a person on the other side. The
-- cursor is the at and id of the last row of the page before.
-- name: ListAuditEventsForOrganization :many
SELECT e.id, e.action, e.subject_type, e.subject_id, e.at,
       m.account_id AS actor_account_id,
       COALESCE(o.name, '')::text AS other_name
FROM audit_events e
LEFT JOIN organization_members m ON m.organization_id = e.organization_id AND m.account_id = e.actor_account_id
LEFT JOIN organizations o ON o.id = e.other_organization_id
WHERE e.organization_id = @organization_id
  AND (sqlc.narg('cursor_at')::timestamptz IS NULL
       OR (e.at, e.id) < (sqlc.narg('cursor_at')::timestamptz, sqlc.narg('cursor_id')::uuid))
ORDER BY e.at DESC, e.id DESC
LIMIT @row_limit;

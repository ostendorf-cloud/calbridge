-- SPDX-License-Identifier: Elastic-2.0

-- ClaimConnection and ClaimSourceConnection run functions that read the connections of any
-- organization, as the owner of the tables. The other queries name an organization. The function
-- sync_connection has no query here: sqlc cannot read its composite type, so internal/syncengine
-- calls it.

-- The next connection that is active or ending, not in the skip list, locked until the
-- transaction ends. See the migration.
-- name: ClaimConnection :one
SELECT * FROM claim_sync_connection(NULL::uuid, @skip::uuid[]);

-- The row of a connection that ended. The key of the copies refuses it while copies remain.
-- name: DeleteEndedConnection :execrows
DELETE FROM connections
WHERE id = @id AND organization_id = @organization_id AND state = 'ending';

-- A connection with its run state. The row of the run state is what a pass locks.
-- name: InsertConnection :exec
WITH connection AS (
    INSERT INTO connections (
        id, organization_id, share_id, source_calendar_id, target_calendar_id, level, max_level, state,
        created_by_account_id, created_at, updated_at
    )
    VALUES (
        @id, @organization_id, @share_id, @source_calendar_id, @target_calendar_id, @level, sqlc.narg('max_level'), @state,
        @created_by_account_id, @now, @now
    )
    RETURNING id, organization_id
)
INSERT INTO connection_sync_state (connection_id, organization_id, created_at, updated_at)
SELECT id, organization_id, @now, @now FROM connection;

-- A page of the connections of the organization with their run state and the counts of their
-- copies, the oldest first, after the keyset cursor (created_at, id). With an ID it is that one
-- connection. A copy without a target event is not there yet, so it does not count as synced.
-- name: ListConnectionViews :many
SELECT c.id, c.share_id, COALESCE((SELECT o.name FROM shares h JOIN organizations o ON o.id = h.from_organization_id
        WHERE h.id = c.share_id AND h.to_organization_id = c.organization_id), '')::text AS share_label,
       (CASE WHEN c.share_id IS NOT NULL THEN share_source_gone(c.share_id)
             ELSE EXISTS (SELECT 1 FROM calendars a WHERE a.id = c.source_calendar_id AND a.gone_at IS NOT NULL)
        END)::boolean AS source_gone,
       EXISTS (SELECT 1 FROM calendars b WHERE b.id = c.target_calendar_id AND b.gone_at IS NOT NULL)::boolean AS target_gone,
       c.source_calendar_id, c.target_calendar_id, c.level, c.max_level, c.state, c.keep_copies,
       c.created_at, c.updated_at,
       s.last_run_at, s.last_synced_at, s.last_error_code, s.last_error_side,
       (SELECT count(*) FROM copies p
        WHERE p.organization_id = c.organization_id AND p.connection_id = c.id
          AND p.state = 'synced' AND p.target_event_id <> '')::bigint AS copies_synced,
       (SELECT count(*) FROM copies p
        WHERE p.organization_id = c.organization_id AND p.connection_id = c.id
          AND p.state = 'needs_attention')::bigint AS copies_needs_attention
FROM connections c
JOIN connection_sync_state s ON s.connection_id = c.id AND s.organization_id = c.organization_id
WHERE c.organization_id = @organization_id
  AND (sqlc.narg('id')::uuid IS NULL OR c.id = sqlc.narg('id')::uuid)
  AND (sqlc.narg('cursor_at')::timestamptz IS NULL
       OR (c.created_at, c.id) > (sqlc.narg('cursor_at')::timestamptz, sqlc.narg('cursor_id')::uuid))
ORDER BY c.created_at, c.id
LIMIT @row_limit;

-- Whether the copies of a connection stay, for the sync engine.
-- name: GetConnectionKeepCopies :one
SELECT keep_copies FROM connections WHERE id = @id AND organization_id = @organization_id;

-- One connection, locked against another change of it until the transaction ends. A pass does
-- not hold this lock.
-- name: LockConnection :one
SELECT id, share_id, level, max_level, state, keep_copies
FROM connections
WHERE id = @id AND organization_id = @organization_id
FOR NO KEY UPDATE;

-- name: UpdateConnection :execrows
UPDATE connections
SET level = @level, max_level = sqlc.narg('max_level'), state = @state, keep_copies = @keep_copies, updated_at = @now
WHERE id = @id AND organization_id = @organization_id AND share_id IS NULL;

-- name: ListConnectionRules :many
SELECT id, position, match, action, created_at
FROM connection_rules
WHERE organization_id = @organization_id AND connection_id = @connection_id
ORDER BY position
LIMIT @row_limit;

-- name: InsertConnectionRule :exec
INSERT INTO connection_rules (id, organization_id, connection_id, position, match, action, created_at, updated_at)
VALUES (@id, @organization_id, @connection_id, @position, @match, @action, @created_at, @updated_at);

-- name: DeleteConnectionRules :exec
DELETE FROM connection_rules WHERE organization_id = @organization_id AND connection_id = @connection_id;

-- The outcome of a pass that ran. A pass that worked has no error code and moves last_synced_at.
-- name: SaveConnectionRunState :exec
UPDATE connection_sync_state
SET last_run_at = @run_at::timestamptz,
    last_synced_at = CASE WHEN sqlc.narg('error_code')::text IS NULL THEN @run_at::timestamptz ELSE last_synced_at END,
    last_error_code = sqlc.narg('error_code')::text,
    last_error_side = sqlc.narg('error_side')::text,
    updated_at = @now::timestamptz
WHERE connection_id = @connection_id AND organization_id = @organization_id;

-- The next active connection that copies from the calendar, not in the skip list, locked until the
-- transaction ends. A locked connection is skipped. See the migration.
-- name: ClaimSourceConnection :one
SELECT * FROM claim_sync_connection(@calendar_id::uuid, @skip::uuid[]);

-- Ends every connection of the organization that is not ending yet. The sync worker removes the
-- copies and then the rows.
-- name: EndConnectionsOfOrganization :execrows
UPDATE connections
SET state = 'ending', updated_at = @now::timestamptz
WHERE organization_id = @organization_id AND state IN ('active', 'paused');

-- name: CountConnectionsOfOrganization :one
SELECT count(*) FROM connections WHERE organization_id = @organization_id;

-- The connections of the organization for the export.
-- name: ListConnectionsOfOrganization :many
SELECT c.id, c.share_id, c.source_calendar_id, c.target_calendar_id, c.level, c.max_level, c.state, c.created_at, c.updated_at,
       s.last_run_at, s.last_synced_at, s.last_error_code, s.last_error_side
FROM connections c
JOIN connection_sync_state s ON s.connection_id = c.id AND s.organization_id = c.organization_id
WHERE c.organization_id = @organization_id
ORDER BY c.created_at, c.id;

-- The rules of every connection of the organization for the export.
-- name: ListConnectionRulesOfOrganization :many
SELECT connection_id, position, match, action
FROM connection_rules
WHERE organization_id = @organization_id
ORDER BY connection_id, position;

-- The rows of the connections that are left after the deadline. The copies go first: their key
-- refuses the delete of a connection.
-- name: DeleteConnectionsOfOrganization :execrows
DELETE FROM connections WHERE organization_id = @organization_id;

-- name: SharedCalendarMatches :one
SELECT same_shared_calendar(@share_id::uuid, @target_id::uuid)::boolean AS matches
FROM shares WHERE id = @share_id AND to_organization_id = @organization_id;

-- name: CountDeletionConnections :one
SELECT ((SELECT count(*) FROM connections WHERE organization_id = @organization_id)
     + (SELECT count(*) FROM shares WHERE from_organization_id = @organization_id
        AND state = 'ended' AND source_calendar_id IS NOT NULL))::bigint AS total;

-- name: ForgetOutgoing :one
SELECT forget_outgoing(@organization_id::uuid, @now::timestamptz)::bigint AS removed;

-- name: ReleaseEndedShares :exec
UPDATE shares SET source_calendar_id = NULL WHERE state = 'ended'
  AND (from_organization_id = @organization_id OR to_organization_id = @organization_id)
  AND source_calendar_id IS NOT NULL;

-- name: ShareSourceGone :one
SELECT share_source_gone(@id::uuid)::boolean AS gone;

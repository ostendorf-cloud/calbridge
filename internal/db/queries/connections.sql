-- SPDX-License-Identifier: Elastic-2.0

-- ClaimConnection and ClaimSourceConnection run functions that read the connections of any
-- organization, as the owner of the tables. The other queries name an organization. The function
-- sync_connection has no query here: sqlc cannot read its composite type, so internal/syncengine
-- calls it.

-- The next connection that is active or ending, not in the skip list, locked until the
-- transaction ends. See the migration.
-- name: ClaimConnection :one
SELECT * FROM claim_connection(@skip::uuid[]);

-- The row of a connection that ended. The key of the copies refuses it while copies remain.
-- name: DeleteEndedConnection :execrows
DELETE FROM connections
WHERE id = @id AND organization_id = @organization_id AND state = 'ending';

-- name: InsertConnection :exec
INSERT INTO connections (
    id, organization_id, source_calendar_id, target_calendar_id, level, state, created_by_account_id,
    created_at, updated_at
)
VALUES (
    @id, @organization_id, @source_calendar_id, @target_calendar_id, @level, @state, @created_by_account_id,
    @now, @now
);

-- The next active connection that copies from the calendar, not in the skip list, locked until the
-- transaction ends. A locked connection is skipped. See the migration.
-- name: ClaimSourceConnection :one
SELECT * FROM claim_source_connection(@calendar_id::uuid, @skip::uuid[]);

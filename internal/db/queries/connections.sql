-- SPDX-License-Identifier: Elastic-2.0

-- ClaimConnection runs a function that reads the connections of any organization, as the owner of
-- the tables. The other queries name an organization. The function sync_connection has no query
-- here: sqlc cannot read its composite type, so internal/syncengine calls it.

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

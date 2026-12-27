-- SPDX-License-Identifier: Elastic-2.0

-- Every query here names an organization in its WHERE clause, except ExpiredAttentionConnections,
-- which finds the connections of every organization.

-- A page of the copies of a connection, after a key, in the order of the key.
-- name: ListCopies :many
SELECT id, organization_id, connection_id, source_instance_key, target_event_id, content_hash, state,
       needs_attention_since, created_at, updated_at
FROM copies
WHERE organization_id = @organization_id AND connection_id = @connection_id AND source_instance_key > @after
ORDER BY source_instance_key
LIMIT @page_size;

-- name: InsertCopy :exec
INSERT INTO copies (id, organization_id, connection_id, source_instance_key, state, created_at, updated_at)
VALUES (@id, @organization_id, @connection_id, @source_instance_key, 'synced', @now, @now);

-- name: UpdateCopyTarget :execrows
UPDATE copies
SET target_event_id = @target_event_id, content_hash = @content_hash, updated_at = @now
WHERE id = @id AND organization_id = @organization_id;

-- Moves the copies of a connection that are in one of the states in @from_states to @state. The time of
-- needs_attention is set only by this move: a copy that already waits keeps its time, because
-- it is not in @from_states.
-- name: SetConnectionCopiesState :execrows
UPDATE copies
SET state = @state,
    needs_attention_since = CASE WHEN @state = 'needs_attention' THEN @now::timestamptz END,
    updated_at = @now
WHERE organization_id = @organization_id AND connection_id = @connection_id AND state = ANY(@from_states::text[]);

-- The copies of a connection that waited since @before or longer become removing.
-- name: SetExpiredCopiesRemoving :execrows
UPDATE copies
SET state = 'removing', needs_attention_since = NULL, updated_at = @now
WHERE organization_id = @organization_id AND connection_id = @connection_id
  AND state = 'needs_attention' AND needs_attention_since <= @before::timestamptz;

-- name: DeleteCopy :execrows
DELETE FROM copies WHERE id = @id AND organization_id = @organization_id;

-- One copy of each connection that has copies that wait since @before or longer. The function runs as the
-- owner of the tables. See the migration.
-- name: ExpiredAttentionConnections :many
SELECT * FROM expired_attention_connections(@before::timestamptz, @page_size::integer);

-- The copies of an organization that are left in target calendars.
-- name: CountCopiesOfOrganization :one
SELECT count(*) FROM copies WHERE organization_id = @organization_id;

-- The copies that are left when the deadline of a deletion passes. The events in the target
-- calendars stay. The key of the copies refuses to delete a connection that still has copies.
-- name: DeleteCopiesOfOrganization :execrows
DELETE FROM copies WHERE organization_id = @organization_id;

-- Forgets the copies of a connection. The events in the target calendar stay.
-- name: DeleteCopiesOfConnection :execrows
DELETE FROM copies WHERE organization_id = @organization_id AND connection_id = @connection_id;

-- The 14 days of the copies that need attention start again.
-- name: RestartAttention :execrows
UPDATE copies
SET needs_attention_since = @now::timestamptz, updated_at = @now
WHERE organization_id = @organization_id AND connection_id = @connection_id AND state = 'needs_attention';

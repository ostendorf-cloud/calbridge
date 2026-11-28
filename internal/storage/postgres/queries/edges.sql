-- Same reasoning as identities.sql: user isolation is two independent
-- layers, the explicit WHERE clause here and row level security in
-- db/migrations. user_id names the edge's owner, not necessarily the
-- owner of source_calendar_id or target_calendar_id; see
-- db/migrations's own reasoning on the cross-user, grant-bounded case.

-- name: CreateEdge :one
INSERT INTO edges (user_id, source_calendar_id, target_calendar_id, detail_level)
VALUES ($1, $2, $3, $4)
RETURNING id, user_id, source_calendar_id, target_calendar_id, detail_level, created_at, updated_at;

-- name: GetEdgeByID :one
SELECT id, user_id, source_calendar_id, target_calendar_id, detail_level, created_at, updated_at
FROM edges
WHERE id = $1 AND user_id = NULLIF(current_setting('app.user_id', true), '')::uuid;

-- name: ListEdges :many
SELECT id, user_id, source_calendar_id, target_calendar_id, detail_level, created_at, updated_at
FROM edges
WHERE user_id = NULLIF(current_setting('app.user_id', true), '')::uuid
ORDER BY created_at;

-- Edges that touch one calendar on either side. internal/sync asks this
-- when a grant over that calendar is revoked: the edges the grant covered
-- have to stop and give back what they wrote, and scanning every edge the
-- user owns to find them does not scale with the topology.

-- name: ListEdgesByCalendar :many
SELECT id, user_id, source_calendar_id, target_calendar_id, detail_level, created_at, updated_at
FROM edges
WHERE (source_calendar_id = $1 OR target_calendar_id = $1)
  AND user_id = NULLIF(current_setting('app.user_id', true), '')::uuid
ORDER BY created_at;

-- The one edges read that is not scoped to the asking user. It counts the
-- edges of every user that name one calendar, other than the edge given,
-- through edges_naming_calendar, a SECURITY DEFINER function that returns
-- the count and no row; see db/migrations. internal/sync asks it before it
-- removes a managed calendar, which an edge of another user may still use.

-- name: CountEdgesNamingCalendar :one
SELECT edges_naming_calendar(sqlc.arg(calendar_id), sqlc.arg(except_edge_id))::bigint AS edge_count;

-- name: UpdateEdgeDetailLevel :one
UPDATE edges
SET detail_level = $2,
    updated_at = now()
WHERE id = $1 AND user_id = NULLIF(current_setting('app.user_id', true), '')::uuid
RETURNING id, user_id, source_calendar_id, target_calendar_id, detail_level, created_at, updated_at;

-- ListEdgeOwners is the one edges query that runs against the pool and
-- not inside a WithUser transaction, for the same reason GetUserByEmail
-- does: the scheduled reconcile has no user to scope to until it knows
-- one. edge_owners is a SECURITY DEFINER function that returns user ids
-- and nothing else; see db/migrations.

-- name: ListEdgeOwners :one
SELECT edge_owners()::uuid[] AS user_ids;

-- name: DeleteEdge :execrows
DELETE FROM edges
WHERE id = $1 AND user_id = NULLIF(current_setting('app.user_id', true), '')::uuid;

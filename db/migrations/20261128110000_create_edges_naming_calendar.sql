-- migrate:up

-- The teardown of an edge removes a managed calendar only when no other
-- edge names it. Every edge is policied on its owner, so a user scoped
-- read sees the edges of that user and none of anybody else's. A calendar
-- shared across a grant is named by edges of more than one user: the
-- owner's edge writing into it and a grantee's edge reading from it. The
-- check has to see all of them, and widening the edges policy to let it
-- would show every user the edges of every other.
--
-- This is the same kind of bypass as edge_owners, narrowed further. It
-- answers one question about one calendar and returns a count, never a
-- row: how many edges other than the one given name the calendar, as
-- source or as target. The caller passes the edge being torn down, which
-- is still stored while its copies go, so it is left out by id.
--
-- search_path is pinned, with pg_temp last, so a caller cannot influence
-- what "edges" resolves to. EXECUTE is revoked from PUBLIC because PostgreSQL grants
-- it there by default, and the explicit grant to the application role
-- (docker-compose.yaml's "grant-app-role" service, charts/calbridge's
-- README for a cluster operator) is what decides who may call it.
--
-- The body names its parameters with the function's own name. A bare
-- name would resolve to a column of edges first, so a later edges column
-- called calendar_id or except_edge_id would silently replace the
-- parameter.
CREATE FUNCTION edges_naming_calendar(calendar_id uuid, except_edge_id uuid) RETURNS bigint
LANGUAGE sql
SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
    SELECT count(*)
    FROM edges
    WHERE (edges.source_calendar_id = edges_naming_calendar.calendar_id
           OR edges.target_calendar_id = edges_naming_calendar.calendar_id)
      AND edges.id <> edges_naming_calendar.except_edge_id;
$$;

REVOKE EXECUTE ON FUNCTION edges_naming_calendar(uuid, uuid) FROM PUBLIC;

-- migrate:down

DROP FUNCTION edges_naming_calendar(uuid, uuid);

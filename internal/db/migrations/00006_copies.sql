-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The copies the sync engine writes into target calendars. See decisions/0001-data-model.md and
-- decisions/0002-sync-model.md. A row maps a source event to its copy by IDs only: no title,
-- description, location or attendee is stored. content_hash is a salted hash of the mapped
-- fields and cannot be reversed.

CREATE TABLE copies (
    id uuid PRIMARY KEY,
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    -- The connection table comes with its own task. Until then this is a plain column. That
    -- task adds the foreign key to connections (id) with ON DELETE RESTRICT, so a connection
    -- row cannot go while copies remain.
    connection_id uuid NOT NULL,
    -- The ID of the source occurrence at its provider. It holds no content.
    source_instance_key text NOT NULL CHECK (source_instance_key <> ''),
    -- Empty while the copy is not yet created, or while its ID is not yet saved.
    target_event_id text NOT NULL DEFAULT '',
    content_hash bytea,
    state text NOT NULL CHECK (state IN ('synced', 'needs_attention', 'removing')),
    needs_attention_since timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT copies_attention_since CHECK ((state = 'needs_attention') = (needs_attention_since IS NOT NULL)),
    CONSTRAINT copies_source_key UNIQUE (connection_id, source_instance_key)
);

-- The sweep looks for copies that were needs_attention for too long.
CREATE INDEX copies_state_idx ON copies (state, needs_attention_since);
CREATE INDEX copies_organization_idx ON copies (organization_id);

-- Row-level security, as for every table with an organization_id (decision 0001).
ALTER TABLE copies ENABLE ROW LEVEL SECURITY;

CREATE POLICY copies_isolation ON copies
    FOR ALL
    USING (organization_id = app_organization_id())
    WITH CHECK (organization_id = app_organization_id());

GRANT SELECT, INSERT, UPDATE, DELETE ON copies TO calbridge_api;

-- The sweep finds the connections with expired copies in every organization, before it has an
-- acting organization. So this one narrow function runs as the owner. It returns one copy of each
-- connection, and the caller reads only the two IDs of it. The caller then sets app.organization_id to each organization, and every later statement is bound
-- by the policy.
-- +goose StatementBegin
CREATE FUNCTION expired_attention_connections(p_before timestamptz, p_limit integer)
RETURNS SETOF copies
LANGUAGE sql
SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
SELECT DISTINCT ON (c.organization_id, c.connection_id) c.*
FROM copies c
WHERE c.state = 'needs_attention' AND c.needs_attention_since <= p_before
ORDER BY c.organization_id, c.connection_id, c.source_instance_key
LIMIT p_limit
$$;
-- +goose StatementEnd

REVOKE EXECUTE ON FUNCTION expired_attention_connections(timestamptz, integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION expired_attention_connections(timestamptz, integer) TO calbridge_api;

-- +goose Down
REVOKE EXECUTE ON FUNCTION expired_attention_connections(timestamptz, integer) FROM calbridge_api;
DROP FUNCTION expired_attention_connections(timestamptz, integer);
REVOKE ALL ON copies FROM calbridge_api;
DROP TABLE copies;

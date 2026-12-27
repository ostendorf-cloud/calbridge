-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The settings and the run state of a connection. See decisions/0014-sync-model.md and
-- decisions/0015-connection-settings-and-run-state.md.

-- A max_level of NULL means the level itself. keep_copies says what happens to the copies of a
-- connection that ends.
ALTER TABLE connections ADD COLUMN max_level text CHECK (max_level IN ('busy', 'title', 'details'));
ALTER TABLE connections ADD COLUMN keep_copies boolean NOT NULL DEFAULT false;
ALTER TABLE connections ADD CONSTRAINT connections_keep_copies_ending CHECK (NOT keep_copies OR state = 'ending');
ALTER TABLE connections ADD CONSTRAINT connections_organization_key UNIQUE (organization_id, id);

CREATE TABLE connection_rules (
    id uuid PRIMARY KEY,
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    connection_id uuid NOT NULL,
    position integer NOT NULL CHECK (position >= 0),
    match jsonb NOT NULL,
    action text NOT NULL CHECK (action IN ('skip', 'busy', 'title', 'details')),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT connection_rules_connection_fk FOREIGN KEY (organization_id, connection_id)
        REFERENCES connections (organization_id, id) ON DELETE CASCADE,
    CONSTRAINT connection_rules_position_key UNIQUE (connection_id, position)
);

CREATE INDEX connection_rules_connection_idx ON connection_rules (organization_id, connection_id);

-- A table of its own: a pass locks the row of this table, so a change of the connection does not
-- wait for the pass.
CREATE TABLE connection_sync_state (
    connection_id uuid PRIMARY KEY,
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    last_run_at timestamptz,
    last_synced_at timestamptz,
    last_error_code text,
    last_error_side text CHECK (last_error_side IN ('source', 'target')),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT connection_sync_state_connection_fk FOREIGN KEY (organization_id, connection_id)
        REFERENCES connections (organization_id, id) ON DELETE CASCADE
);

CREATE INDEX connection_sync_state_connection_idx ON connection_sync_state (organization_id, connection_id);

INSERT INTO connection_sync_state (connection_id, organization_id, created_at, updated_at)
SELECT id, organization_id, now(), now() FROM connections;

ALTER TABLE connection_rules ENABLE ROW LEVEL SECURITY;
CREATE POLICY connection_rules_isolation ON connection_rules
    FOR ALL
    USING (organization_id = app_organization_id())
    WITH CHECK (organization_id = app_organization_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON connection_rules TO calbridge_api;

ALTER TABLE connection_sync_state ENABLE ROW LEVEL SECURITY;
CREATE POLICY connection_sync_state_isolation ON connection_sync_state
    FOR ALL
    USING (organization_id = app_organization_id())
    WITH CHECK (organization_id = app_organization_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON connection_sync_state TO calbridge_api;

-- The claims lock the run state and not the connection. Their signature and result stay.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION claim_connection(p_skip uuid[])
RETURNS SETOF connections
LANGUAGE sql
SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
SELECT c.*
FROM connections c
JOIN connection_sync_state s ON s.connection_id = c.id AND s.organization_id = c.organization_id
WHERE c.state IN ('active', 'ending')
  AND c.id <> ALL(p_skip)
ORDER BY c.id
LIMIT 1
FOR NO KEY UPDATE OF s SKIP LOCKED
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION claim_source_connection(p_calendar_id uuid, p_skip uuid[])
RETURNS SETOF connections
LANGUAGE sql
SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
SELECT c.*
FROM connections c
JOIN connection_sync_state s ON s.connection_id = c.id AND s.organization_id = c.organization_id
WHERE c.source_calendar_id = p_calendar_id
  AND c.state = 'active'
  AND c.id <> ALL(p_skip)
ORDER BY c.id
LIMIT 1
FOR NO KEY UPDATE OF s SKIP LOCKED
$$;
-- +goose StatementEnd

-- One more column at the end. A caller names its columns. The block hides the statement from sqlc,
-- which does not keep composite types and so cannot alter one.
-- +goose StatementBegin
DO $$ BEGIN
    ALTER TYPE sync_connection_row ADD ATTRIBUTE max_level text;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION sync_connection(p_id uuid)
RETURNS SETOF sync_connection_row
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
SELECT c.id, c.organization_id, c.level, c.state,
       sg.id, sg.provider, s.provider_calendar_id,
       tg.id, tg.provider, t.provider_calendar_id, c.max_level
FROM connections c
JOIN calendars s ON s.id = c.source_calendar_id
JOIN calendar_grants sg ON sg.id = s.grant_id
JOIN calendars t ON t.id = c.target_calendar_id
JOIN calendar_grants tg ON tg.id = t.grant_id
WHERE c.id = p_id
$$;
-- +goose StatementEnd

-- The 14 days do not run out during a pause, and copies that are to be kept are never swept.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION expired_attention_connections(p_before timestamptz, p_limit integer)
RETURNS SETOF copies
LANGUAGE sql
SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
SELECT DISTINCT ON (c.organization_id, c.connection_id) c.*
FROM copies c
JOIN connections n ON n.id = c.connection_id AND n.organization_id = c.organization_id
WHERE c.state = 'needs_attention' AND c.needs_attention_since <= p_before
  AND n.state <> 'paused' AND NOT n.keep_copies
ORDER BY c.organization_id, c.connection_id, c.source_instance_key
LIMIT p_limit
$$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION expired_attention_connections(p_before timestamptz, p_limit integer)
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
DROP FUNCTION sync_connection(uuid);
-- +goose StatementBegin
DO $$ BEGIN
    ALTER TYPE sync_connection_row DROP ATTRIBUTE max_level;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION sync_connection(p_id uuid)
RETURNS SETOF sync_connection_row
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
SELECT c.id, c.organization_id, c.level, c.state,
       sg.id, sg.provider, s.provider_calendar_id,
       tg.id, tg.provider, t.provider_calendar_id
FROM connections c
JOIN calendars s ON s.id = c.source_calendar_id
JOIN calendar_grants sg ON sg.id = s.grant_id
JOIN calendars t ON t.id = c.target_calendar_id
JOIN calendar_grants tg ON tg.id = t.grant_id
WHERE c.id = p_id
$$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION sync_connection(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION sync_connection(uuid) TO calbridge_api;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION claim_connection(p_skip uuid[])
RETURNS SETOF connections
LANGUAGE sql
SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
SELECT c.*
FROM connections c
WHERE c.state IN ('active', 'ending')
  AND c.id <> ALL(p_skip)
ORDER BY c.id
LIMIT 1
FOR NO KEY UPDATE SKIP LOCKED
$$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION claim_source_connection(p_calendar_id uuid, p_skip uuid[])
RETURNS SETOF connections
LANGUAGE sql
SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
SELECT c.*
FROM connections c
WHERE c.source_calendar_id = p_calendar_id
  AND c.state = 'active'
  AND c.id <> ALL(p_skip)
ORDER BY c.id
LIMIT 1
FOR NO KEY UPDATE SKIP LOCKED
$$;
-- +goose StatementEnd
REVOKE ALL ON connection_sync_state FROM calbridge_api;
DROP TABLE connection_sync_state;
REVOKE ALL ON connection_rules FROM calbridge_api;
DROP TABLE connection_rules;
ALTER TABLE connections DROP CONSTRAINT connections_organization_key;
ALTER TABLE connections DROP CONSTRAINT connections_keep_copies_ending;
ALTER TABLE connections DROP COLUMN keep_copies;
ALTER TABLE connections DROP COLUMN max_level;

-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The connections the sync engine passes: one source calendar copied into one target calendar at
-- a level. See decisions/0001-data-model.md and decisions/0002-sync-model.md.

-- A connection references a calendar together with its organization, so both calendars have to
-- belong to the organization of the connection.
ALTER TABLE calendars ADD CONSTRAINT calendars_organization_key UNIQUE (organization_id, id);

CREATE TABLE connections (
    id uuid PRIMARY KEY,
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    source_calendar_id uuid NOT NULL,
    target_calendar_id uuid NOT NULL,
    level text NOT NULL CHECK (level IN ('busy', 'title', 'details')),
    state text NOT NULL CHECK (state IN ('active', 'paused', 'ending')),
    created_by_account_id uuid REFERENCES accounts (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    -- NO ACTION: a calendar, and with it a grant, cannot be deleted while a connection uses it.
    -- Deleting the organization still works, because it cascades to both tables in one statement.
    CONSTRAINT connections_source_fk FOREIGN KEY (organization_id, source_calendar_id)
        REFERENCES calendars (organization_id, id),
    CONSTRAINT connections_target_fk FOREIGN KEY (organization_id, target_calendar_id)
        REFERENCES calendars (organization_id, id),
    CONSTRAINT connections_distinct_calendars CHECK (source_calendar_id <> target_calendar_id),
    -- One connection for each direction.
    CONSTRAINT connections_direction_key UNIQUE (source_calendar_id, target_calendar_id)
);

CREATE INDEX connections_organization_idx ON connections (organization_id);
CREATE INDEX connections_state_idx ON connections (state);

-- Row-level security, as for every table with an organization_id (decision 0001).
ALTER TABLE connections ENABLE ROW LEVEL SECURITY;

CREATE POLICY connections_isolation ON connections
    FOR ALL
    USING (organization_id = app_organization_id())
    WITH CHECK (organization_id = app_organization_id());

GRANT SELECT, INSERT, UPDATE, DELETE ON connections TO calbridge_api;

-- This is the key that the comment of 00007_copies.sql announced: a connection row cannot go
-- while copies remain.
ALTER TABLE copies ADD CONSTRAINT copies_connection_fk
    FOREIGN KEY (connection_id) REFERENCES connections (id) ON DELETE RESTRICT;

CREATE TYPE sync_connection_row AS (
    id uuid, organization_id uuid, level text, state text,
    source_grant_id uuid, source_provider text, source_provider_calendar_id text,
    target_grant_id uuid, target_provider text, target_provider_calendar_id text
);

-- The engine and the sweep look a connection up by its ID before an organization is set, so this
-- lookup runs as the owner. It returns IDs and settings only, no calendar name and no secret.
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

-- The next connection to pass, of any organization, with its row, and its lock until the transaction ends. The
-- caller then sets app.organization_id. The lock is FOR NO KEY UPDATE and not FOR UPDATE: the
-- insert of a copy takes FOR KEY SHARE on the connection row in another transaction, which
-- FOR NO KEY UPDATE lets through.
-- +goose StatementBegin
CREATE FUNCTION claim_connection(p_skip uuid[])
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

REVOKE EXECUTE ON FUNCTION claim_connection(uuid[]) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION claim_connection(uuid[]) TO calbridge_api;

-- +goose Down
REVOKE EXECUTE ON FUNCTION claim_connection(uuid[]) FROM calbridge_api;
DROP FUNCTION claim_connection(uuid[]);
REVOKE EXECUTE ON FUNCTION sync_connection(uuid) FROM calbridge_api;
DROP FUNCTION sync_connection(uuid);
DROP TYPE sync_connection_row;
ALTER TABLE copies DROP CONSTRAINT copies_connection_fk;
REVOKE ALL ON connections FROM calbridge_api;
DROP TABLE connections;
ALTER TABLE calendars DROP CONSTRAINT calendars_organization_key;

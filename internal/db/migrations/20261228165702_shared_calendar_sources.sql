-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- Each side pins its own endpoint. See decision 0017.
ALTER TABLE shares
    ADD COLUMN source_calendar_id uuid,
    ADD CONSTRAINT shares_source_fk FOREIGN KEY (from_organization_id, source_calendar_id)
        REFERENCES calendars (organization_id, id),
    ADD CONSTRAINT shares_receiver_source_key UNIQUE (id, to_organization_id, source_calendar_id);
CREATE INDEX shares_source_idx ON shares (from_organization_id, source_calendar_id);

ALTER TABLE connections
    ADD COLUMN share_id uuid UNIQUE,
    ADD COLUMN local_source_id uuid GENERATED ALWAYS AS
        (CASE WHEN share_id IS NULL THEN source_calendar_id END) STORED;
ALTER TABLE connections
    DROP CONSTRAINT connections_source_fk,
    ADD CONSTRAINT connections_source_fk FOREIGN KEY (organization_id, local_source_id)
        REFERENCES calendars (organization_id, id),
    ADD CONSTRAINT connections_share_fk FOREIGN KEY (share_id, organization_id, source_calendar_id)
        REFERENCES shares (id, to_organization_id, source_calendar_id),
    ADD CONSTRAINT connections_shared_settings CHECK
        (share_id IS NULL OR (max_level IS NULL AND NOT keep_copies AND state IN ('active', 'ending')));
CREATE INDEX connections_local_source_idx ON connections (organization_id, local_source_id);

ALTER TABLE audit_events DROP CONSTRAINT audit_events_action_check;
ALTER TABLE audit_events ADD CONSTRAINT audit_events_action_check
    CHECK (action IN ('share.offered', 'share.accepted', 'share.level_changed', 'share.ended', 'share.expired', 'share.bound', 'share.connected'));

-- The previous worker uses one organization for both grants.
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
WHERE c.share_id IS NULL AND c.state IN ('active', 'ending')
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
WHERE c.share_id IS NULL AND c.source_calendar_id = p_calendar_id
  AND c.state = 'active'
  AND c.id <> ALL(p_skip)
ORDER BY c.id
LIMIT 1
FOR NO KEY UPDATE OF s SKIP LOCKED
$$;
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
WHERE c.share_id IS NULL AND c.id = p_id
$$;
-- +goose StatementEnd


-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM connections WHERE share_id IS NOT NULL) THEN
        RAISE EXCEPTION 'wait for shared connections to finish cleanup';
    END IF;
    IF EXISTS (SELECT 1 FROM shares WHERE source_calendar_id IS NOT NULL) THEN
        RAISE EXCEPTION 'end bound shares before rollback';
    END IF;
END $$;
-- +goose StatementEnd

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

-- Preserve the append-only history. Enforce the old action list for new rows.
ALTER TABLE audit_events DROP CONSTRAINT audit_events_action_check;
ALTER TABLE audit_events ADD CONSTRAINT audit_events_action_check
    CHECK (action IN ('share.offered', 'share.accepted', 'share.level_changed', 'share.ended', 'share.expired')) NOT VALID;

ALTER TABLE connections DROP CONSTRAINT connections_source_fk,
    DROP CONSTRAINT connections_share_fk, DROP CONSTRAINT connections_shared_settings;
ALTER TABLE connections DROP COLUMN local_source_id, DROP COLUMN share_id;
ALTER TABLE connections ADD CONSTRAINT connections_source_fk FOREIGN KEY (organization_id, source_calendar_id)
    REFERENCES calendars (organization_id, id);
ALTER TABLE shares DROP COLUMN source_calendar_id;

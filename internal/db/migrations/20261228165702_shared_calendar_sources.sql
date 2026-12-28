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
    CHECK (action IN ('share.offered', 'share.accepted', 'share.level_changed', 'share.ended', 'share.expired',
                      'identity.added', 'identity.removed', 'identity.passkey_counter_rejected', 'share.bound', 'share.connected'));

-- Accept still runs through accept_share. A receiver may end a share, but only
-- its sender can write a live offer or alter a live binding.
CREATE POLICY shares_offer ON shares AS RESTRICTIVE FOR INSERT
    WITH CHECK (from_organization_id = app_organization_id() AND state = 'proposed'
                AND to_organization_id IS NULL AND source_calendar_id IS NULL);
CREATE POLICY shares_change ON shares AS RESTRICTIVE FOR UPDATE
    USING (true)
    WITH CHECK (from_organization_id = app_organization_id() OR state = 'ended');
REVOKE UPDATE, DELETE ON shares FROM calbridge_api;
GRANT UPDATE (state, level, source_calendar_id, ended_at, ended_by_account_id, updated_at)
    ON shares TO calbridge_api;

CREATE POLICY connections_acceptance ON connections AS RESTRICTIVE FOR INSERT
    WITH CHECK (share_id IS NULL OR (state = 'active' AND EXISTS (
        SELECT 1 FROM shares h WHERE h.id = connections.share_id
          AND h.to_organization_id = connections.organization_id
          AND h.source_calendar_id = connections.source_calendar_id
          AND h.state = 'accepted' AND h.level = connections.level
    )));
CREATE POLICY rules_local ON connection_rules AS RESTRICTIVE FOR ALL
    USING (EXISTS (SELECT 1 FROM connections c
                   WHERE c.id = connection_rules.connection_id AND c.share_id IS NULL
                     AND c.organization_id = connection_rules.organization_id));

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


-- A null calendar selects the periodic queue, a calendar selects the push queue.
-- +goose StatementBegin
CREATE FUNCTION claim_sync_connection(p_calendar_id uuid, p_skip uuid[])
RETURNS SETOF connections
LANGUAGE sql SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
SELECT c.*
FROM connections c
JOIN connection_sync_state r ON r.connection_id = c.id AND r.organization_id = c.organization_id
LEFT JOIN shares h ON h.id = c.share_id AND h.to_organization_id = c.organization_id
    AND h.source_calendar_id = c.source_calendar_id
WHERE c.id <> ALL(p_skip)
  AND ((c.state = 'ending' AND p_calendar_id IS NULL AND (c.share_id IS NULL OR h.state = 'ended'))
    OR (c.state = 'active' AND (p_calendar_id IS NULL OR c.source_calendar_id = p_calendar_id)
        AND (c.share_id IS NULL OR (h.state = 'accepted' AND h.level = c.level))))
ORDER BY c.id
LIMIT 1
FOR NO KEY UPDATE OF r SKIP LOCKED
$$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION claim_sync_connection(uuid, uuid[]) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION claim_sync_connection(uuid, uuid[]) TO calbridge_api;

-- +goose StatementBegin
CREATE FUNCTION sync_endpoints(p_id uuid)
RETURNS TABLE (id uuid, organization_id uuid, level text, state text,
    source_grant_id uuid, source_provider text, source_provider_calendar_id text,
    target_grant_id uuid, target_provider text, target_provider_calendar_id text,
    max_level text, source_organization_id uuid, share_id uuid)
LANGUAGE sql SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
SELECT c.id, c.organization_id, c.level, c.state,
       sg.id, sg.provider, s.provider_calendar_id,
       tg.id, tg.provider, t.provider_calendar_id, c.max_level, s.organization_id, c.share_id
FROM connections c
JOIN calendars s ON s.id = c.source_calendar_id
JOIN calendar_grants sg ON sg.id = s.grant_id AND sg.organization_id = s.organization_id
JOIN calendars t ON t.id = c.target_calendar_id AND t.organization_id = c.organization_id
JOIN calendar_grants tg ON tg.id = t.grant_id AND tg.organization_id = t.organization_id
WHERE c.id = p_id AND (c.share_id IS NULL OR EXISTS (
    SELECT 1 FROM shares h
    WHERE h.id = c.share_id AND h.to_organization_id = c.organization_id
      AND h.source_calendar_id = s.id AND h.from_organization_id = s.organization_id
      AND ((c.state = 'active' AND h.state = 'accepted' AND h.level = c.level AND s.tracked)
        OR (c.state = 'ending' AND h.state = 'ended'))
    FOR SHARE OF h
))
$$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION sync_endpoints(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION sync_endpoints(uuid) TO calbridge_api;

-- +goose StatementBegin
CREATE FUNCTION shared_source_active(p_id uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
SELECT EXISTS (
    SELECT 1 FROM shares h JOIN connections c ON c.share_id = h.id
    WHERE h.id = p_id AND h.from_organization_id = app_organization_id()
      AND h.state = 'accepted' AND c.state = 'active' AND c.level = h.level
      AND c.organization_id = h.to_organization_id AND c.source_calendar_id = h.source_calendar_id
)
$$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION shared_source_active(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION shared_source_active(uuid) TO calbridge_api;

-- The caller has changed the locked share. Derive the entire update from that row.
-- +goose StatementBegin
CREATE FUNCTION apply_share(p_id uuid, p_org uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
DECLARE
    h shares%ROWTYPE;
    c connections%ROWTYPE;
BEGIN
    SELECT * INTO STRICT h FROM shares
    WHERE id = p_id AND p_org = app_organization_id()
      AND (from_organization_id = p_org OR (state = 'ended' AND to_organization_id = p_org))
    FOR UPDATE;
    SELECT * INTO c FROM connections
    WHERE share_id = h.id AND organization_id = h.to_organization_id
      AND source_calendar_id = h.source_calendar_id FOR NO KEY UPDATE;
    IF NOT FOUND THEN
        IF h.state = 'ended' THEN
            UPDATE shares SET source_calendar_id = NULL WHERE id = h.id;
        END IF;
        RETURN;
    END IF;
    IF h.state = 'ended' THEN
        UPDATE connections SET state = 'ending', updated_at = h.updated_at
        WHERE id = c.id AND organization_id = h.to_organization_id;
    ELSIF h.state = 'accepted' AND c.state = 'active' THEN
        UPDATE connections SET level = h.level, updated_at = h.updated_at
        WHERE id = c.id AND organization_id = h.to_organization_id;
        IF (c.level = 'details' AND h.level <> 'details') OR (c.level = 'title' AND h.level = 'busy') THEN
            UPDATE copies SET state = 'removing', needs_attention_since = NULL, updated_at = h.updated_at
            WHERE connection_id = c.id AND organization_id = h.to_organization_id;
        END IF;
    END IF;
END
$$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION apply_share(uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION apply_share(uuid, uuid) TO calbridge_api;

-- Compare Google endpoints without giving the receiver a provider ID.
-- +goose StatementBegin
CREATE FUNCTION same_shared_calendar(p_share uuid, p_target uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
SELECT COALESCE((
    SELECT sg.provider = 'google' AND tg.provider = 'google' AND s.provider_calendar_id = t.provider_calendar_id
    FROM shares h
    JOIN calendars s ON s.id = h.source_calendar_id AND s.organization_id = h.from_organization_id
    JOIN calendars t ON t.id = p_target AND t.organization_id = h.to_organization_id
    JOIN calendar_grants sg ON sg.id = s.grant_id AND sg.organization_id = s.organization_id
    JOIN calendar_grants tg ON tg.id = t.grant_id AND tg.organization_id = t.organization_id
    WHERE h.id = p_share AND h.to_organization_id = app_organization_id() AND h.state = 'accepted'
      AND s.tracked
), true)
$$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION same_shared_calendar(uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION same_shared_calendar(uuid, uuid) TO calbridge_api;

-- +goose StatementBegin
CREATE FUNCTION forget_outgoing(p_org uuid, p_now timestamptz) RETURNS bigint
LANGUAGE plpgsql SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
DECLARE
    ids uuid[];
    removed bigint;
BEGIN
    IF NOT EXISTS (SELECT 1 FROM organizations o JOIN accounts a ON a.id = o.owner_account_id
        WHERE o.id = app_organization_id() AND o.id = p_org AND o.kind = 'personal'
          AND a.state = 'deleting' AND a.deletion_requested_at <= p_now - interval '168 hours') THEN
        RAISE EXCEPTION 'deletion deadline required';
    END IF;
    SELECT array_agg(c.id) INTO ids
    FROM shares h JOIN connections c ON c.share_id = h.id AND c.organization_id = h.to_organization_id
        AND c.source_calendar_id = h.source_calendar_id
    WHERE h.from_organization_id = p_org AND h.state = 'ended' AND c.state = 'ending';
    DELETE FROM copies WHERE connection_id = ANY(ids);
    GET DIAGNOSTICS removed = ROW_COUNT;
    DELETE FROM connections WHERE id = ANY(ids);
    RETURN removed;
END
$$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION forget_outgoing(uuid, timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION forget_outgoing(uuid, timestamptz) TO calbridge_api;

-- +goose StatementBegin
CREATE FUNCTION share_status(p_id uuid) RETURNS text
LANGUAGE sql STABLE SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
SELECT CASE
    WHEN r.last_error_code IS NULL THEN 'ok'
    WHEN (h.from_organization_id = app_organization_id() AND r.last_error_side = 'source')
      OR (h.to_organization_id = app_organization_id() AND r.last_error_side = 'target')
    THEN r.last_error_code
    ELSE 'trouble' END
FROM shares h JOIN connections c ON c.share_id = h.id AND c.organization_id = h.to_organization_id
    AND c.source_calendar_id = h.source_calendar_id
JOIN connection_sync_state r ON r.connection_id = c.id AND r.organization_id = c.organization_id
WHERE h.id = p_id AND app_organization_id() IN (h.from_organization_id, h.to_organization_id)
$$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION share_status(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION share_status(uuid) TO calbridge_api;

-- +goose Down
DROP POLICY rules_local ON connection_rules;
DROP POLICY connections_acceptance ON connections;
DROP POLICY shares_change ON shares;
DROP POLICY shares_offer ON shares;
REVOKE UPDATE (state, level, source_calendar_id, ended_at, ended_by_account_id, updated_at)
    ON shares FROM calbridge_api;
GRANT UPDATE, DELETE ON shares TO calbridge_api;
DROP FUNCTION share_status(uuid);
DROP FUNCTION forget_outgoing(uuid, timestamptz);
DROP FUNCTION same_shared_calendar(uuid, uuid);
DROP FUNCTION apply_share(uuid, uuid);
DROP FUNCTION shared_source_active(uuid);
DROP FUNCTION sync_endpoints(uuid);
DROP FUNCTION claim_sync_connection(uuid, uuid[]);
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
    CHECK (action IN ('share.offered', 'share.accepted', 'share.level_changed', 'share.ended', 'share.expired',
                      'identity.added', 'identity.removed', 'identity.passkey_counter_rejected')) NOT VALID;

ALTER TABLE connections DROP CONSTRAINT connections_source_fk,
    DROP CONSTRAINT connections_share_fk, DROP CONSTRAINT connections_shared_settings;
ALTER TABLE connections DROP COLUMN local_source_id, DROP COLUMN share_id;
ALTER TABLE connections ADD CONSTRAINT connections_source_fk FOREIGN KEY (organization_id, source_calendar_id)
    REFERENCES calendars (organization_id, id);
ALTER TABLE shares DROP COLUMN source_calendar_id;

-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
ALTER TABLE calendars
    ADD COLUMN missing_since timestamptz,
    ADD COLUMN gone_at timestamptz,
    ADD COLUMN returned_at timestamptz,
    ADD CONSTRAINT calendars_gone_after_missing
        CHECK (gone_at IS NULL OR missing_since IS NOT NULL) NOT VALID;
ALTER TABLE calendars VALIDATE CONSTRAINT calendars_gone_after_missing;
ALTER TABLE calendar_grants ADD COLUMN calendars_polled_at timestamptz;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION claim_due_grant(
    p_providers text[], p_skip uuid[], p_due_before timestamptz, p_now timestamptz, p_slack_seconds integer
)
RETURNS SETOF calendar_grants
LANGUAGE sql
SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
SELECT g.*
FROM calendar_grants g
WHERE g.status = 'ok'
  AND g.provider = ANY(p_providers)
  AND g.id <> ALL(p_skip)
  AND (
      g.calendars_polled_at IS NULL OR g.calendars_polled_at <= CASE
                  WHEN g.poll_interval_seconds IS NULL THEN p_due_before
                  ELSE p_now + p_slack_seconds * interval '1 second' - g.poll_interval_seconds * interval '1 second'
              END
      OR EXISTS (
          SELECT 1 FROM calendars c
          LEFT JOIN calendar_sync_state s ON s.calendar_id = c.id
          WHERE c.grant_id = g.id AND c.tracked AND c.gone_at IS NULL AND (
              s.last_synced_at IS NULL
              OR s.last_synced_at <= CASE
                  WHEN g.poll_interval_seconds IS NULL THEN p_due_before
                  ELSE p_now + p_slack_seconds * interval '1 second' - g.poll_interval_seconds * interval '1 second'
              END
          )
      )
  )
ORDER BY LEAST(COALESCE(g.calendars_polled_at, '-infinity'::timestamptz), (
    SELECT min(s.last_synced_at) FROM calendars c
    JOIN calendar_sync_state s ON s.calendar_id = c.id
    WHERE c.grant_id = g.id AND c.tracked AND c.gone_at IS NULL
)), g.id
LIMIT 1
FOR UPDATE OF g SKIP LOCKED
$$;
-- +goose StatementEnd

REVOKE EXECUTE ON FUNCTION claim_due_grant(text[], uuid[], timestamptz, timestamptz, integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION claim_due_grant(text[], uuid[], timestamptz, timestamptz, integer) TO calbridge_api;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION claim_channel_grant(p_skip uuid[], p_now timestamptz, p_provider text DEFAULT 'google')
RETURNS SETOF calendar_grants
LANGUAGE sql
SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
SELECT g.*
FROM calendar_grants g
WHERE g.provider = p_provider
  AND g.status = 'ok'
  AND g.id <> ALL(p_skip)
  AND (
      EXISTS (
          SELECT 1 FROM calendars c
          WHERE c.grant_id = g.id AND c.tracked AND c.gone_at IS NULL
            AND EXISTS (SELECT 1 FROM connections n WHERE n.source_calendar_id = c.id AND n.state = 'active')
            AND NOT EXISTS (SELECT 1 FROM push_channels ch WHERE ch.calendar_id = c.id)
      )
      OR EXISTS (
          SELECT 1 FROM push_channels ch
          JOIN calendars c ON c.id = ch.calendar_id
          WHERE c.grant_id = g.id
            AND (
                ch.renew_at <= p_now
                OR NOT (
                    c.tracked AND c.gone_at IS NULL
                    AND EXISTS (SELECT 1 FROM connections n WHERE n.source_calendar_id = c.id AND n.state = 'active')
                )
            )
      )
  )
ORDER BY g.id
LIMIT 1
FOR UPDATE OF g SKIP LOCKED
$$;
-- +goose StatementEnd

REVOKE EXECUTE ON FUNCTION claim_channel_grant(uuid[], timestamptz, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION claim_channel_grant(uuid[], timestamptz, text) TO calbridge_api;
DROP FUNCTION sync_endpoints(uuid);
-- +goose StatementBegin
CREATE FUNCTION sync_endpoints(p_id uuid)
RETURNS TABLE (id uuid, organization_id uuid, level text, state text,
    source_grant_id uuid, source_provider text, source_provider_calendar_id text,
    target_grant_id uuid, target_provider text, target_provider_calendar_id text,
    max_level text, source_organization_id uuid, share_id uuid, source_gone boolean, target_gone boolean)
LANGUAGE sql SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
SELECT c.id, c.organization_id, c.level, c.state,
       sg.id, sg.provider, s.provider_calendar_id,
       tg.id, tg.provider, t.provider_calendar_id, c.max_level, s.organization_id, c.share_id,
       s.gone_at IS NOT NULL, t.gone_at IS NOT NULL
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
CREATE OR REPLACE FUNCTION expired_attention_connections(p_before timestamptz, p_limit integer)
RETURNS SETOF copies
LANGUAGE sql
SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
SELECT DISTINCT ON (c.organization_id, c.connection_id) c.*
FROM copies c
JOIN connections n ON n.id = c.connection_id AND n.organization_id = c.organization_id
JOIN calendars s ON s.id = n.source_calendar_id
JOIN calendars t ON t.id = n.target_calendar_id
WHERE s.missing_since IS NULL AND t.missing_since IS NULL
  AND COALESCE(GREATEST(s.returned_at, t.returned_at), '-infinity'::timestamptz) <= p_before
  AND c.state = 'needs_attention' AND c.needs_attention_since <= p_before
  AND n.state <> 'paused' AND NOT n.keep_copies
ORDER BY c.organization_id, c.connection_id, c.source_instance_key
LIMIT p_limit
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION share_source_gone(p_id uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
SELECT EXISTS (
    SELECT 1 FROM shares h
    JOIN calendars c ON c.id = h.source_calendar_id AND c.organization_id = h.from_organization_id
    WHERE h.id = p_id AND c.gone_at IS NOT NULL
      AND app_organization_id() IN (h.from_organization_id, h.to_organization_id)
)
$$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION share_source_gone(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION share_source_gone(uuid) TO calbridge_api;

-- +goose Down
DROP FUNCTION share_source_gone(uuid);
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
DROP FUNCTION sync_endpoints(uuid);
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
CREATE OR REPLACE FUNCTION claim_channel_grant(p_skip uuid[], p_now timestamptz, p_provider text DEFAULT 'google')
RETURNS SETOF calendar_grants
LANGUAGE sql
SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
SELECT g.*
FROM calendar_grants g
WHERE g.provider = p_provider
  AND g.status = 'ok'
  AND g.id <> ALL(p_skip)
  AND (
      EXISTS (
          SELECT 1 FROM calendars c
          WHERE c.grant_id = g.id AND c.tracked
            AND EXISTS (SELECT 1 FROM connections n WHERE n.source_calendar_id = c.id AND n.state = 'active')
            AND NOT EXISTS (SELECT 1 FROM push_channels ch WHERE ch.calendar_id = c.id)
      )
      OR EXISTS (
          SELECT 1 FROM push_channels ch
          JOIN calendars c ON c.id = ch.calendar_id
          WHERE c.grant_id = g.id
            AND (
                ch.renew_at <= p_now
                OR NOT (
                    c.tracked
                    AND EXISTS (SELECT 1 FROM connections n WHERE n.source_calendar_id = c.id AND n.state = 'active')
                )
            )
      )
  )
ORDER BY g.id
LIMIT 1
FOR UPDATE OF g SKIP LOCKED
$$;
-- +goose StatementEnd

REVOKE EXECUTE ON FUNCTION claim_channel_grant(uuid[], timestamptz, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION claim_channel_grant(uuid[], timestamptz, text) TO calbridge_api;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION claim_due_grant(
    p_providers text[], p_skip uuid[], p_due_before timestamptz, p_now timestamptz, p_slack_seconds integer
)
RETURNS SETOF calendar_grants
LANGUAGE sql
SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
SELECT g.*
FROM calendar_grants g
WHERE g.status = 'ok'
  AND g.provider = ANY(p_providers)
  AND g.id <> ALL(p_skip)
  AND (
      NOT EXISTS (SELECT 1 FROM calendars c WHERE c.grant_id = g.id)
      OR EXISTS (
          SELECT 1 FROM calendars c
          LEFT JOIN calendar_sync_state s ON s.calendar_id = c.id
          WHERE c.grant_id = g.id AND c.tracked AND (
              s.last_synced_at IS NULL
              OR s.last_synced_at <= CASE
                  WHEN g.poll_interval_seconds IS NULL THEN p_due_before
                  ELSE p_now + p_slack_seconds * interval '1 second' - g.poll_interval_seconds * interval '1 second'
              END
          )
      )
  )
ORDER BY COALESCE((
    SELECT min(s.last_synced_at) FROM calendars c
    JOIN calendar_sync_state s ON s.calendar_id = c.id
    WHERE c.grant_id = g.id AND c.tracked
), '-infinity'::timestamptz), g.id
LIMIT 1
FOR UPDATE OF g SKIP LOCKED
$$;
-- +goose StatementEnd

REVOKE EXECUTE ON FUNCTION claim_due_grant(text[], uuid[], timestamptz, timestamptz, integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION claim_due_grant(text[], uuid[], timestamptz, timestamptz, integer) TO calbridge_api;

ALTER TABLE calendar_grants DROP COLUMN calendars_polled_at;
ALTER TABLE calendars DROP CONSTRAINT calendars_gone_after_missing,
    DROP COLUMN missing_since, DROP COLUMN gone_at, DROP COLUMN returned_at;

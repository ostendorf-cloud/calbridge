-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The push channels of Google Calendar (events.watch). One channel watches one calendar and sends
-- a notification when it changes. Polling stays the floor (decision 0002). The row holds what the
-- webhook and the renewal need and no event content: the plain token goes to Google once and is
-- never stored, only its SHA-256 hash.

CREATE TABLE push_channels (
    -- The channel ID that is sent to Google.
    id uuid PRIMARY KEY,
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    calendar_id uuid NOT NULL REFERENCES calendars (id) ON DELETE CASCADE,
    provider text NOT NULL CHECK (provider = 'google'),
    -- The opaque resourceId of Google, needed to stop the channel.
    provider_resource_id text NOT NULL CHECK (provider_resource_id <> ''),
    token_hash bytea NOT NULL CHECK (octet_length(token_hash) = 32),
    expires_at timestamptz NOT NULL,
    -- When the keeper replaces the channel: half of the granted lifetime, at most a day before the end.
    renew_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL
);

CREATE INDEX push_channels_calendar_idx ON push_channels (calendar_id);
CREATE INDEX push_channels_organization_idx ON push_channels (organization_id);

-- Row-level security, as for every table with an organization_id (decision 0001).
ALTER TABLE push_channels ENABLE ROW LEVEL SECURITY;

CREATE POLICY push_channels_isolation ON push_channels
    FOR ALL
    USING (organization_id = app_organization_id())
    WITH CHECK (organization_id = app_organization_id());

GRANT SELECT, INSERT, DELETE ON push_channels TO calbridge_api;

-- The webhook knows the channel ID and no organization, so this lookup runs as the owner. It
-- returns the row, with the hash of the token for the comparison, and nothing of the grant.
-- +goose StatementBegin
CREATE FUNCTION push_channel(p_id uuid)
RETURNS SETOF push_channels
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
SELECT ch.*
FROM push_channels ch
WHERE ch.id = p_id
$$;
-- +goose StatementEnd

REVOKE EXECUTE ON FUNCTION push_channel(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION push_channel(uuid) TO calbridge_api;

-- The next active connection that copies from the calendar, not in the skip list, with the lock of
-- claim_connection: a pass never runs at the same time as one of the sync worker or of another
-- replica. A connection that is locked is skipped, because its pass reads the change anyway.
-- +goose StatementBegin
CREATE FUNCTION claim_source_connection(p_calendar_id uuid, p_skip uuid[])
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

REVOKE EXECUTE ON FUNCTION claim_source_connection(uuid, uuid[]) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION claim_source_connection(uuid, uuid[]) TO calbridge_api;

-- The next Google grant that is ok and has channel work, locked like the poller locks it, so the
-- poller and another replica skip it meanwhile. A calendar is watchable when it is tracked and the
-- source of an active connection. The work is a watchable calendar without a channel, a channel that
-- is due for renewal and a channel of a calendar that is not watchable any more.
-- +goose StatementBegin
CREATE FUNCTION claim_channel_grant(p_skip uuid[], p_now timestamptz)
RETURNS SETOF calendar_grants
LANGUAGE sql
SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
SELECT g.*
FROM calendar_grants g
WHERE g.provider = 'google'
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

REVOKE EXECUTE ON FUNCTION claim_channel_grant(uuid[], timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION claim_channel_grant(uuid[], timestamptz) TO calbridge_api;

-- +goose Down
REVOKE EXECUTE ON FUNCTION claim_channel_grant(uuid[], timestamptz) FROM calbridge_api;
DROP FUNCTION claim_channel_grant(uuid[], timestamptz);
REVOKE EXECUTE ON FUNCTION claim_source_connection(uuid, uuid[]) FROM calbridge_api;
DROP FUNCTION claim_source_connection(uuid, uuid[]);
REVOKE EXECUTE ON FUNCTION push_channel(uuid) FROM calbridge_api;
DROP FUNCTION push_channel(uuid);
REVOKE ALL ON push_channels FROM calbridge_api;
DROP TABLE push_channels;

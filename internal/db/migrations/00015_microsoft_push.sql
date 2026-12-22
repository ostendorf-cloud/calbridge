-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The change notifications of Microsoft Graph use the push channels of 00010 (decision 0012). A
-- Graph subscription is a channel: provider_resource_id holds the ID Graph gave it, and
-- token_hash the SHA-256 of its clientState. Graph has no header that names our channel ID, so
-- its notifications are found by the subscription ID. A subscription is renewed in place, and a
-- lifecycle notification can ask for that early, so the API updates rows.
ALTER TABLE push_channels DROP CONSTRAINT push_channels_provider_check;
ALTER TABLE push_channels ADD CONSTRAINT push_channels_provider_check
    CHECK (provider IN ('google', 'microsoft'));

-- Google gives every channel of one calendar the same resource ID, so only Microsoft is unique.
CREATE UNIQUE INDEX push_channels_microsoft_subscription_idx ON push_channels (provider_resource_id)
    WHERE provider = 'microsoft';

GRANT UPDATE ON push_channels TO calbridge_api;

-- The webhook of Microsoft knows subscription IDs and no organization, so this lookup runs as the
-- owner, like push_channel. One call finds every subscription a body names, so an
-- unauthenticated request costs one query however many notifications it holds.
-- +goose StatementBegin
CREATE FUNCTION push_channels_of_resources(p_provider text, p_resource_ids text[])
RETURNS SETOF push_channels
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
SELECT ch.*
FROM push_channels ch
WHERE ch.provider = p_provider AND ch.provider_resource_id = ANY(p_resource_ids)
$$;
-- +goose StatementEnd

REVOKE EXECUTE ON FUNCTION push_channels_of_resources(text, text[]) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION push_channels_of_resources(text, text[]) TO calbridge_api;

-- claim_channel_grant of 00010 for any provider. The default keeps the call with two arguments
-- working, which a server of the release before makes while it is replaced.
DROP FUNCTION claim_channel_grant(uuid[], timestamptz);

-- +goose StatementBegin
CREATE FUNCTION claim_channel_grant(p_skip uuid[], p_now timestamptz, p_provider text DEFAULT 'google')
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

-- +goose Down
REVOKE EXECUTE ON FUNCTION claim_channel_grant(uuid[], timestamptz, text) FROM calbridge_api;
DROP FUNCTION claim_channel_grant(uuid[], timestamptz, text);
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
REVOKE EXECUTE ON FUNCTION push_channels_of_resources(text, text[]) FROM calbridge_api;
DROP FUNCTION push_channels_of_resources(text, text[]);
REVOKE UPDATE ON push_channels FROM calbridge_api;
DELETE FROM push_channels WHERE provider <> 'google';
DROP INDEX push_channels_microsoft_subscription_idx;
ALTER TABLE push_channels DROP CONSTRAINT push_channels_provider_check;
ALTER TABLE push_channels ADD CONSTRAINT push_channels_provider_check CHECK (provider = 'google');

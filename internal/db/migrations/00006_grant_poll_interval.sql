-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The iCloud provider, and a read interval for each grant. See decisions/0006-poll-interval.md.
-- A null interval means the interval of the server, which is how the grants of Google and
-- Microsoft keep reading as before.

ALTER TABLE calendar_grants DROP CONSTRAINT calendar_grants_provider_check;
ALTER TABLE calendar_grants ADD CONSTRAINT calendar_grants_provider_check
    CHECK (provider IN ('google', 'microsoft', 'icloud'));

ALTER TABLE calendar_grants ADD COLUMN poll_interval_seconds integer
    CONSTRAINT calendar_grants_poll_interval CHECK (poll_interval_seconds BETWEEN 300 AND 86400);

-- The poller picks the next due grant. A grant with its own interval is due when its calendars
-- were last read that long ago, less p_slack_seconds, which is half a tick: the pass of the last
-- tick ended a little after the tick began. A grant without one uses p_due_before.
DROP FUNCTION claim_due_grant(text[], uuid[], timestamptz);

-- +goose StatementBegin
CREATE FUNCTION claim_due_grant(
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

-- +goose Down
REVOKE EXECUTE ON FUNCTION claim_due_grant(text[], uuid[], timestamptz, timestamptz, integer) FROM calbridge_api;
DROP FUNCTION claim_due_grant(text[], uuid[], timestamptz, timestamptz, integer);

-- +goose StatementBegin
CREATE FUNCTION claim_due_grant(p_providers text[], p_skip uuid[], p_due_before timestamptz)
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
          WHERE c.grant_id = g.id AND c.tracked AND (s.last_synced_at IS NULL OR s.last_synced_at <= p_due_before)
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

REVOKE EXECUTE ON FUNCTION claim_due_grant(text[], uuid[], timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION claim_due_grant(text[], uuid[], timestamptz) TO calbridge_api;

DELETE FROM calendar_grants WHERE provider = 'icloud';
ALTER TABLE calendar_grants DROP COLUMN poll_interval_seconds;
ALTER TABLE calendar_grants DROP CONSTRAINT calendar_grants_provider_check;
ALTER TABLE calendar_grants ADD CONSTRAINT calendar_grants_provider_check
    CHECK (provider IN ('google', 'microsoft'));

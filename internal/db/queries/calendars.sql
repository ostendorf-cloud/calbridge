-- SPDX-License-Identifier: Elastic-2.0

-- Every query here names an organization in its WHERE clause, except ClaimDueGrant, which picks
-- the next grant of any organization and returns its organization.

-- name: FindGrantByAccount :one
SELECT id FROM calendar_grants
WHERE organization_id = @organization_id AND provider = @provider AND provider_account_id = @provider_account_id
FOR UPDATE;

-- name: InsertGrant :exec
INSERT INTO calendar_grants (
    id, organization_id, connected_by_account_id, provider, provider_account_id, provider_email, scopes,
    credential_ciphertext, credential_nonce, credential_key_id, status, status_reason, created_at, updated_at,
    poll_interval_seconds
)
VALUES (
    @id, @organization_id, @connected_by_account_id, @provider, @provider_account_id, @provider_email, @scopes,
    @credential_ciphertext, @credential_nonce, @credential_key_id, 'ok', NULL, @now, @now,
    sqlc.narg('poll_interval_seconds')::integer
);

-- A new connect of a known account: new credential, and the grant is ok again.
-- name: ReconnectGrant :exec
UPDATE calendar_grants
SET connected_by_account_id = @connected_by_account_id, provider_email = @provider_email, scopes = @scopes,
    credential_ciphertext = @credential_ciphertext, credential_nonce = @credential_nonce,
    credential_key_id = @credential_key_id, status = 'ok', status_reason = NULL, updated_at = @now,
    poll_interval_seconds = COALESCE(sqlc.narg('poll_interval_seconds')::integer, poll_interval_seconds)
WHERE id = @id AND organization_id = @organization_id;

-- name: GetGrant :one
SELECT * FROM calendar_grants WHERE id = @id AND organization_id = @organization_id;

-- The same, locked until the transaction ends. It waits while the poller holds the grant.
-- name: GetGrantForUpdate :one
SELECT * FROM calendar_grants WHERE id = @id AND organization_id = @organization_id FOR UPDATE;

-- The next grant that is ok, of a provider that is on, not in the skip list, with a due calendar list
-- or with a tracked calendar that was never read or is due. A calendar is due when it was last read
-- before @due_before, or, for a grant with its own interval, that interval before @now plus the
-- slack. The function runs as the owner of the tables and locks the grant until the transaction
-- ends. See the migration.
-- name: ClaimDueGrant :one
SELECT * FROM claim_due_grant(@providers::text[], @skip::uuid[], @due_before::timestamptz, @now::timestamptz, @slack_seconds::integer);

-- The same test as ClaimDueGrant, after the lock and with the organization set. Another replica may
-- have read the grant between the claim and the lock.
-- name: GrantIsDue :one
SELECT (g.status = 'ok' AND (
    g.calendars_polled_at IS NULL OR g.calendars_polled_at <= CASE
                WHEN g.poll_interval_seconds IS NULL THEN sqlc.arg(due_before)::timestamptz
                ELSE sqlc.arg(now)::timestamptz + sqlc.arg(slack_seconds)::integer * interval '1 second' - g.poll_interval_seconds * interval '1 second'
            END
    OR EXISTS (
        SELECT 1 FROM calendars c
        LEFT JOIN calendar_sync_state s ON s.calendar_id = c.id
        WHERE c.grant_id = g.id AND c.tracked AND c.gone_at IS NULL AND (
            s.last_synced_at IS NULL
            OR s.last_synced_at <= CASE
                WHEN g.poll_interval_seconds IS NULL THEN sqlc.arg(due_before)::timestamptz
                ELSE sqlc.arg(now)::timestamptz + sqlc.arg(slack_seconds)::integer * interval '1 second' - g.poll_interval_seconds * interval '1 second'
            END
        )
    )
))::boolean AS due
FROM calendar_grants g
WHERE g.id = @id AND g.organization_id = @organization_id;

-- name: UpdateGrantCredential :exec
UPDATE calendar_grants
SET credential_ciphertext = @credential_ciphertext, credential_nonce = @credential_nonce,
    credential_key_id = @credential_key_id, scopes = @scopes, updated_at = @now
WHERE id = @id AND organization_id = @organization_id;

-- name: SetGrantStatus :exec
UPDATE calendar_grants
SET status = @status, status_reason = @status_reason, updated_at = @now
WHERE id = @id AND organization_id = @organization_id;

-- A new calendar gets the tracked value of the call. A known one keeps its own and takes the
-- name, the color and the role of the provider.
-- name: UpsertCalendar :exec
INSERT INTO calendars (id, organization_id, grant_id, provider_calendar_id, display_name, color, access_role, tracked, created_at)
VALUES (@id, @organization_id, @grant_id, @provider_calendar_id, @display_name, @color, @access_role, @tracked, @now)
ON CONFLICT (grant_id, provider_calendar_id) DO UPDATE
SET display_name = EXCLUDED.display_name, color = EXCLUDED.color, access_role = EXCLUDED.access_role,
    missing_since = NULL, gone_at = NULL,
    returned_at = CASE WHEN calendars.gone_at IS NOT NULL THEN EXCLUDED.created_at ELSE calendars.returned_at END
WHERE calendars.organization_id = EXCLUDED.organization_id;

-- name: ListCalendarsOfGrant :many
SELECT c.id, c.provider_calendar_id, c.display_name, c.color, c.access_role, c.tracked
FROM calendars c
WHERE c.grant_id = @grant_id AND c.organization_id = @organization_id
ORDER BY c.created_at, c.id;

-- name: ListTrackedCalendars :many
SELECT c.id, c.provider_calendar_id, c.display_name,
       s.sync_token_ciphertext, s.sync_token_nonce, s.sync_token_key_id
FROM calendars c
LEFT JOIN calendar_sync_state s ON s.calendar_id = c.id AND s.organization_id = c.organization_id
WHERE c.grant_id = @grant_id AND c.organization_id = @organization_id AND c.tracked AND c.gone_at IS NULL
ORDER BY c.created_at, c.id;

-- A pass that worked. The count is set on a full pass only.
-- name: SaveSyncSuccess :exec
INSERT INTO calendar_sync_state (
    calendar_id, organization_id, sync_token_ciphertext, sync_token_nonce, sync_token_key_id,
    last_synced_at, last_error_code, events_in_window
)
VALUES (@calendar_id, @organization_id, @sync_token_ciphertext, @sync_token_nonce, @sync_token_key_id,
        @now::timestamptz, NULL, COALESCE(sqlc.narg('events_in_window')::integer, 0))
ON CONFLICT (calendar_id) DO UPDATE
SET sync_token_ciphertext = EXCLUDED.sync_token_ciphertext, sync_token_nonce = EXCLUDED.sync_token_nonce,
    sync_token_key_id = EXCLUDED.sync_token_key_id, last_synced_at = EXCLUDED.last_synced_at,
    last_error_code = NULL,
    events_in_window = COALESCE(sqlc.narg('events_in_window')::integer, calendar_sync_state.events_in_window)
WHERE calendar_sync_state.organization_id = EXCLUDED.organization_id;

-- A pass that failed. The token and the time of the last good pass stay.
-- name: SaveSyncError :exec
INSERT INTO calendar_sync_state (calendar_id, organization_id, last_error_code)
VALUES (@calendar_id, @organization_id, @last_error_code)
ON CONFLICT (calendar_id) DO UPDATE
SET last_error_code = EXCLUDED.last_error_code
WHERE calendar_sync_state.organization_id = EXCLUDED.organization_id;

-- name: GetSyncState :one
SELECT * FROM calendar_sync_state WHERE calendar_id = @calendar_id AND organization_id = @organization_id;

-- name: SetGrantPollInterval :execrows
UPDATE calendar_grants
SET poll_interval_seconds = sqlc.narg('poll_interval_seconds')::integer, updated_at = @now
WHERE id = @id AND organization_id = @organization_id;

-- name: ListGrants :many
SELECT * FROM calendar_grants
WHERE organization_id = @organization_id
ORDER BY created_at, id;

-- The calendars of the organization, or of one grant, with the code of the last failed pass.
-- name: ListCalendarViews :many
SELECT c.grant_id, c.id, c.provider_calendar_id, c.display_name, c.color, c.access_role, c.tracked,
       c.gone_at, s.last_error_code, s.last_synced_at
FROM calendars c
LEFT JOIN calendar_sync_state s ON s.calendar_id = c.id AND s.organization_id = c.organization_id
WHERE c.organization_id = @organization_id
  AND (sqlc.narg('grant_id')::uuid IS NULL OR c.grant_id = sqlc.narg('grant_id')::uuid)
ORDER BY c.created_at, c.id;

-- name: SetCalendarTracked :execrows
UPDATE calendars
SET tracked = @tracked
WHERE id = @id AND grant_id = @grant_id AND organization_id = @organization_id;

-- name: DeleteGrant :execrows
DELETE FROM calendar_grants WHERE id = @id AND organization_id = @organization_id;

-- Whether a connection uses a calendar of the grant, as source or as target.
-- name: CalendarsOfGrantInUse :one
SELECT EXISTS (
    SELECT 1 FROM connections x
    JOIN calendars c ON c.id IN (x.source_calendar_id, x.target_calendar_id)
    WHERE c.grant_id = @grant_id AND c.organization_id = @organization_id AND x.organization_id = @organization_id
    UNION ALL
    SELECT 1 FROM shares h JOIN calendars c ON c.id = h.source_calendar_id
    WHERE h.from_organization_id = @organization_id AND c.organization_id = @organization_id
      AND c.grant_id = @grant_id
)::boolean AS in_use;

-- name: CalendarInUse :one
SELECT EXISTS (
    SELECT 1 FROM connections x
    JOIN calendars c ON c.id IN (x.source_calendar_id, x.target_calendar_id)
    WHERE x.organization_id = @organization_id AND c.id = @calendar_id AND c.grant_id = @grant_id
    UNION ALL
    SELECT 1 FROM shares h JOIN calendars c ON c.id = h.source_calendar_id
    WHERE h.from_organization_id = @organization_id AND c.organization_id = @organization_id
      AND c.grant_id = @grant_id AND c.id = @calendar_id
)::boolean AS in_use;

-- The calendar accounts of an organization.
-- name: CountGrantsOfOrganization :one
SELECT count(*) FROM calendar_grants WHERE organization_id = @organization_id;

-- The grants of the organization for the export: no credential and no ID of the provider account.
-- name: ListGrantsForExport :many
SELECT id, provider, provider_email, scopes, status, status_reason, created_at, updated_at
FROM calendar_grants
WHERE organization_id = @organization_id
ORDER BY created_at, id;

-- The calendars of the organization for the export.
-- name: ListCalendarsForExport :many
SELECT id, grant_id, display_name, color, access_role, tracked, created_at, gone_at
FROM calendars
WHERE organization_id = @organization_id
ORDER BY created_at, id;

-- One calendar with what decides whether it can be a source or a target of a connection.
-- name: GetCalendarForConnection :one
SELECT c.id, c.display_name, c.provider_calendar_id, c.access_role, c.grant_id, g.provider, g.scopes, c.gone_at
FROM calendars c
JOIN calendar_grants g ON g.id = c.grant_id AND g.organization_id = c.organization_id
WHERE c.id = @id AND c.organization_id = @organization_id;

-- name: ReleaseExpiredSources :exec
UPDATE shares SET source_calendar_id = NULL, updated_at = @now
WHERE from_organization_id = @organization_id AND state = 'proposed'
  AND expires_at <= @now AND source_calendar_id IS NOT NULL;

-- name: MarkMissingCalendars :exec
UPDATE calendars
SET missing_since = COALESCE(missing_since, @now::timestamptz),
    gone_at = CASE WHEN missing_since <= @missed_before::timestamptz THEN @now::timestamptz END
WHERE organization_id = @organization_id AND grant_id = @grant_id AND gone_at IS NULL
  AND provider_calendar_id <> ALL(@listed::text[]);

-- name: SetGrantCalendarsPolled :exec
UPDATE calendar_grants SET calendars_polled_at = @now::timestamptz
WHERE organization_id = @organization_id AND id = @id;

-- name: DeleteGoneCalendars :execrows
DELETE FROM calendars c
WHERE c.organization_id = @organization_id AND c.grant_id = @grant_id AND c.gone_at IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM connections x WHERE x.organization_id = c.organization_id
                  AND c.id IN (x.source_calendar_id, x.target_calendar_id))
  AND NOT EXISTS (SELECT 1 FROM shares h WHERE h.from_organization_id = c.organization_id
                  AND h.source_calendar_id = c.id);

-- name: GrantUsedElsewhere :one
SELECT grant_used_elsewhere(@grant_id::uuid)::boolean AS used_elsewhere;

-- SPDX-License-Identifier: Elastic-2.0

-- Every query here names an organization in its WHERE clause, except three: ClaimDueGrant, which
-- picks the next grant of any organization and returns its organization, and the two counts
-- of the operator, CountCredentialsByKey and CountSyncTokensByKey, which look across
-- organizations to tell whether a key is still in use.

-- name: FindGrantByAccount :one
SELECT id FROM calendar_grants
WHERE organization_id = @organization_id AND provider = @provider AND provider_account_id = @provider_account_id
FOR UPDATE;

-- name: InsertGrant :exec
INSERT INTO calendar_grants (
    id, organization_id, connected_by_account_id, provider, provider_account_id, provider_email, scopes,
    credential_ciphertext, credential_nonce, credential_key_id, status, status_reason, created_at, updated_at
)
VALUES (
    @id, @organization_id, @connected_by_account_id, @provider, @provider_account_id, @provider_email, @scopes,
    @credential_ciphertext, @credential_nonce, @credential_key_id, 'ok', NULL, @now, @now
);

-- A new connect of a known account: new credential, and the grant is ok again.
-- name: ReconnectGrant :exec
UPDATE calendar_grants
SET connected_by_account_id = @connected_by_account_id, provider_email = @provider_email, scopes = @scopes,
    credential_ciphertext = @credential_ciphertext, credential_nonce = @credential_nonce,
    credential_key_id = @credential_key_id, status = 'ok', status_reason = NULL, updated_at = @now
WHERE id = @id AND organization_id = @organization_id;

-- name: GetGrant :one
SELECT * FROM calendar_grants WHERE id = @id AND organization_id = @organization_id;

-- The next grant that is ok, of a provider that is on, not in the skip list, with no calendar yet
-- or with a tracked calendar that was never read or last read before @due_before. The lock keeps
-- another replica away from it until the transaction ends.
-- name: ClaimDueGrant :one
SELECT g.* FROM calendar_grants g
WHERE g.status = 'ok'
  AND g.provider = ANY(@providers::text[])
  AND g.id <> ALL(@skip::uuid[])
  AND (
      NOT EXISTS (SELECT 1 FROM calendars c WHERE c.grant_id = g.id)
      OR EXISTS (
          SELECT 1 FROM calendars c
          LEFT JOIN calendar_sync_state s ON s.calendar_id = c.id
          WHERE c.grant_id = g.id AND c.tracked AND (s.last_synced_at IS NULL OR s.last_synced_at <= @due_before::timestamptz)
      )
  )
ORDER BY COALESCE((
    SELECT min(s.last_synced_at) FROM calendars c
    JOIN calendar_sync_state s ON s.calendar_id = c.id
    WHERE c.grant_id = g.id AND c.tracked
), '-infinity'::timestamptz), g.id
LIMIT 1
FOR UPDATE OF g SKIP LOCKED;

-- The same test as ClaimDueGrant, after the lock. Another replica may have read the grant between the
-- claim and the lock.
-- name: GrantIsDue :one
SELECT (g.status = 'ok' AND (
    NOT EXISTS (SELECT 1 FROM calendars c WHERE c.grant_id = g.id)
    OR EXISTS (
        SELECT 1 FROM calendars c
        LEFT JOIN calendar_sync_state s ON s.calendar_id = c.id
        WHERE c.grant_id = g.id AND c.tracked AND (s.last_synced_at IS NULL OR s.last_synced_at <= @due_before::timestamptz)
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
SET display_name = EXCLUDED.display_name, color = EXCLUDED.color, access_role = EXCLUDED.access_role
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
WHERE c.grant_id = @grant_id AND c.organization_id = @organization_id AND c.tracked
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

-- name: CountCredentialsByKey :one
SELECT count(*) FROM calendar_grants WHERE credential_key_id = @key_id::text;

-- name: CountSyncTokensByKey :one
SELECT count(*) FROM calendar_sync_state WHERE sync_token_key_id = @key_id::text;

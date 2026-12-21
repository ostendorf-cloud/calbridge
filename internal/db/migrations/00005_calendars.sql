-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- Connected provider accounts, their calendars and the sync state. See decisions/0001-data-model.md.
-- A credential and a sync token are stored encrypted (AES-256-GCM, a nonce for each row, the ID
-- of the key). No column holds event content: the sync state keeps an encrypted token, times,
-- an error code and a count.

CREATE TABLE calendar_grants (
    id uuid PRIMARY KEY,
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    connected_by_account_id uuid REFERENCES accounts (id) ON DELETE SET NULL,
    provider text NOT NULL CHECK (provider IN ('google', 'microsoft')),
    provider_account_id text NOT NULL CHECK (provider_account_id <> ''),
    provider_email text NOT NULL,
    scopes text[] NOT NULL,
    credential_ciphertext bytea NOT NULL,
    credential_nonce bytea NOT NULL CHECK (octet_length(credential_nonce) = 12),
    credential_key_id text NOT NULL CHECK (credential_key_id <> ''),
    status text NOT NULL CHECK (status IN ('ok', 'needs_attention')),
    -- A code, never provider text. The codes of internal/connector and credential_unreadable.
    status_reason text,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT calendar_grants_reason_matches_status CHECK ((status = 'ok') = (status_reason IS NULL)),
    CONSTRAINT calendar_grants_reason_code CHECK (
        status_reason IS NULL OR status_reason IN (
            'reauthorize', 'forbidden', 'not_found', 'throttled', 'unavailable', 'invalid_response',
            'credential_unreadable'
        )
    ),
    CONSTRAINT calendar_grants_account_key UNIQUE (organization_id, provider, provider_account_id)
);

-- The poller looks for grants that are ok.
CREATE INDEX calendar_grants_status_idx ON calendar_grants (status);

CREATE TABLE calendars (
    id uuid PRIMARY KEY,
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    grant_id uuid NOT NULL REFERENCES calendar_grants (id) ON DELETE CASCADE,
    provider_calendar_id text NOT NULL CHECK (provider_calendar_id <> ''),
    display_name text NOT NULL,
    color text NOT NULL,
    access_role text NOT NULL CHECK (access_role IN ('owner', 'writer', 'reader')),
    tracked boolean NOT NULL,
    created_at timestamptz NOT NULL,
    CONSTRAINT calendars_provider_key UNIQUE (grant_id, provider_calendar_id)
);

CREATE INDEX calendars_organization_idx ON calendars (organization_id);

CREATE TABLE calendar_sync_state (
    calendar_id uuid PRIMARY KEY REFERENCES calendars (id) ON DELETE CASCADE,
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    -- The whole cursor (window and token) of the connector, encrypted. The three columns are
    -- all null or all set.
    sync_token_ciphertext bytea,
    sync_token_nonce bytea CHECK (sync_token_nonce IS NULL OR octet_length(sync_token_nonce) = 12),
    sync_token_key_id text CHECK (sync_token_key_id IS NULL OR sync_token_key_id <> ''),
    last_synced_at timestamptz,
    last_error_code text CHECK (
        last_error_code IS NULL OR last_error_code IN (
            'reauthorize', 'forbidden', 'not_found', 'throttled', 'unavailable', 'invalid_response'
        )
    ),
    -- A count of the events of the window after the last full pass. Never an event.
    events_in_window integer NOT NULL DEFAULT 0 CHECK (events_in_window >= 0),
    CONSTRAINT calendar_sync_state_token_together CHECK (
        (sync_token_ciphertext IS NULL) = (sync_token_nonce IS NULL)
        AND (sync_token_nonce IS NULL) = (sync_token_key_id IS NULL)
    )
);

CREATE INDEX calendar_sync_state_organization_idx ON calendar_sync_state (organization_id);

-- Row-level security, as for every table with an organization_id (decision 0001). The API sets
-- app.organization_id for each transaction.
ALTER TABLE calendar_grants ENABLE ROW LEVEL SECURITY;
ALTER TABLE calendars ENABLE ROW LEVEL SECURITY;
ALTER TABLE calendar_sync_state ENABLE ROW LEVEL SECURITY;

CREATE POLICY calendar_grants_isolation ON calendar_grants
    FOR ALL
    USING (organization_id = app_organization_id())
    WITH CHECK (organization_id = app_organization_id());
CREATE POLICY calendars_isolation ON calendars
    FOR ALL
    USING (organization_id = app_organization_id())
    WITH CHECK (organization_id = app_organization_id());
CREATE POLICY calendar_sync_state_isolation ON calendar_sync_state
    FOR ALL
    USING (organization_id = app_organization_id())
    WITH CHECK (organization_id = app_organization_id());

GRANT SELECT, INSERT, UPDATE, DELETE ON calendar_grants, calendars, calendar_sync_state TO calbridge_api;

-- The poller picks the next grant of any organization, before it has an acting organization. So
-- this one narrow function runs as the owner, like the lookup of an offer by its token. It locks
-- the grant it returns until the end of the caller's transaction, and another replica skips it.
-- The caller then sets app.organization_id to the organization of the grant, and every later
-- statement is bound by the policies.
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

-- +goose Down
REVOKE EXECUTE ON FUNCTION claim_due_grant(text[], uuid[], timestamptz) FROM calbridge_api;
DROP FUNCTION claim_due_grant(text[], uuid[], timestamptz);
REVOKE ALL ON calendar_grants, calendars, calendar_sync_state FROM calbridge_api;
DROP TABLE calendar_sync_state;
DROP TABLE calendars;
DROP TABLE calendar_grants;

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

-- +goose Down
DROP TABLE calendar_sync_state;
DROP TABLE calendars;
DROP TABLE calendar_grants;

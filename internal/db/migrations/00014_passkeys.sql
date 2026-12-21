-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- Passkeys. See decisions/0011-passkeys.md. A passkey is a row in identities with provider
-- 'passkey' and the credential ID as subject. The credential row holds what the sign-in needs to
-- check a signature. Neither table has an organization column, so neither has row-level security,
-- like identities and sessions.
CREATE TABLE passkey_credentials (
    identity_id uuid PRIMARY KEY REFERENCES identities (id) ON DELETE CASCADE,
    public_key bytea NOT NULL,
    sign_count bigint NOT NULL CHECK (sign_count >= 0),
    transports text[] NOT NULL DEFAULT '{}',
    aaguid bytea NOT NULL CHECK (octet_length(aaguid) = 16),
    backup_eligible boolean NOT NULL,
    backup_state boolean NOT NULL,
    attestation_type text NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

-- A started registration or login. The browser holds a random token in its own cookie and the row
-- is found by the hash of that token. A row lives at most 5 minutes and is deleted on first use.
-- A registration row carries the account that adds the passkey.
CREATE TABLE passkey_ceremonies (
    id uuid PRIMARY KEY,
    browser_hash bytea NOT NULL UNIQUE CHECK (octet_length(browser_hash) = 32),
    kind text NOT NULL CHECK (kind IN ('register', 'login')),
    account_id uuid REFERENCES accounts (id) ON DELETE CASCADE,
    CHECK ((kind = 'register') = (account_id IS NOT NULL)),
    session_data jsonb NOT NULL,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL
);

CREATE INDEX passkey_ceremonies_expires_idx ON passkey_ceremonies (expires_at);

ALTER TABLE audit_events DROP CONSTRAINT audit_events_action_check;
ALTER TABLE audit_events ADD CONSTRAINT audit_events_action_check
    CHECK (action IN ('share.offered', 'share.accepted', 'share.level_changed', 'share.ended', 'share.expired',
                      'identity.added', 'identity.removed', 'identity.passkey_counter_rejected'));

GRANT SELECT, INSERT, UPDATE, DELETE ON passkey_credentials TO calbridge_api;
GRANT SELECT, INSERT, DELETE ON passkey_ceremonies TO calbridge_api;

-- +goose Down
DELETE FROM audit_events WHERE action = 'identity.passkey_counter_rejected';

ALTER TABLE audit_events DROP CONSTRAINT audit_events_action_check;
ALTER TABLE audit_events ADD CONSTRAINT audit_events_action_check
    CHECK (action IN ('share.offered', 'share.accepted', 'share.level_changed', 'share.ended', 'share.expired',
                      'identity.added', 'identity.removed'));

REVOKE ALL ON passkey_ceremonies FROM calbridge_api;
REVOKE ALL ON passkey_credentials FROM calbridge_api;
DROP TABLE passkey_ceremonies;
DROP TABLE passkey_credentials;
DELETE FROM identities WHERE provider = 'passkey';

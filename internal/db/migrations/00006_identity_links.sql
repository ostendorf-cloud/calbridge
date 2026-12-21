-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- Identity linking and the sign-in with Microsoft. See
-- decisions/0006-identity-linking-and-microsoft-sign-in.md.

ALTER TABLE signin_attempts DROP CONSTRAINT signin_attempts_provider_check;
ALTER TABLE signin_attempts ADD CONSTRAINT signin_attempts_provider_check
    CHECK (provider IN ('google', 'microsoft'));

-- The account that links an identity. Null for a sign-in.
ALTER TABLE signin_attempts ADD COLUMN link_account_id uuid REFERENCES accounts (id) ON DELETE CASCADE;

ALTER TABLE audit_events DROP CONSTRAINT audit_events_action_check;
ALTER TABLE audit_events ADD CONSTRAINT audit_events_action_check
    CHECK (action IN ('share.offered', 'share.accepted', 'share.level_changed', 'share.ended', 'share.expired',
                      'identity.added', 'identity.removed'));

ALTER TABLE audit_events DROP CONSTRAINT audit_events_subject_type_check;
ALTER TABLE audit_events ADD CONSTRAINT audit_events_subject_type_check
    CHECK (subject_type IN ('share', 'identity'));

-- +goose Down
DELETE FROM audit_events WHERE action IN ('identity.added', 'identity.removed');
DELETE FROM signin_attempts WHERE provider = 'microsoft';

ALTER TABLE audit_events DROP CONSTRAINT audit_events_subject_type_check;
ALTER TABLE audit_events ADD CONSTRAINT audit_events_subject_type_check CHECK (subject_type IN ('share'));

ALTER TABLE audit_events DROP CONSTRAINT audit_events_action_check;
ALTER TABLE audit_events ADD CONSTRAINT audit_events_action_check
    CHECK (action IN ('share.offered', 'share.accepted', 'share.level_changed', 'share.ended', 'share.expired'));

ALTER TABLE signin_attempts DROP COLUMN link_account_id;

ALTER TABLE signin_attempts DROP CONSTRAINT signin_attempts_provider_check;
ALTER TABLE signin_attempts ADD CONSTRAINT signin_attempts_provider_check CHECK (provider IN ('google'));

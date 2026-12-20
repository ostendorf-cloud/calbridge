-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- Shares between organizations and the audit trail. See decisions/0005-sharing.md, which
-- amends the shares table of decisions/0001-data-model.md.

-- An offer from one organization to an e-mail address. The token of the offer is random. Only
-- its SHA-256 hash is stored. to_organization_id is null until the offer is accepted.
CREATE TABLE shares (
    id uuid PRIMARY KEY,
    -- Set when connections exist. No foreign key until then.
    connection_id uuid,
    from_organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    to_organization_id uuid REFERENCES organizations (id) ON DELETE CASCADE,
    to_email text NOT NULL CHECK (to_email <> '' AND to_email = lower(to_email)),
    level text NOT NULL CHECK (level IN ('busy', 'title', 'details')),
    state text NOT NULL CHECK (state IN ('proposed', 'accepted', 'ended')),
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    expires_at timestamptz NOT NULL,
    proposed_by_account_id uuid NOT NULL REFERENCES accounts (id),
    accepted_by_account_id uuid REFERENCES accounts (id),
    accepted_at timestamptz,
    ended_at timestamptz,
    ended_by_account_id uuid REFERENCES accounts (id),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT shares_other_side CHECK (to_organization_id IS NULL OR to_organization_id <> from_organization_id),
    CONSTRAINT shares_accepted_has_to_side CHECK (
        accepted_at IS NULL OR (to_organization_id IS NOT NULL AND accepted_by_account_id IS NOT NULL)
    ),
    CONSTRAINT shares_accepted_state CHECK (
        state <> 'accepted' OR (to_organization_id IS NOT NULL AND accepted_by_account_id IS NOT NULL AND accepted_at IS NOT NULL)
    ),
    CONSTRAINT shares_ended_state CHECK ((state = 'ended') = (ended_at IS NOT NULL))
);

CREATE INDEX shares_from_organization_idx ON shares (from_organization_id, state);
CREATE INDEX shares_to_organization_idx ON shares (to_organization_id, state);

-- The audit trail. Append only: no query updates or deletes a row. It holds no event content
-- and no provider token. other_organization_id has no foreign key, so the history of one
-- side survives the deletion of the other.
CREATE TABLE audit_events (
    id uuid PRIMARY KEY,
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    actor_account_id uuid REFERENCES accounts (id) ON DELETE SET NULL,
    action text NOT NULL CHECK (action IN ('share.offered', 'share.accepted', 'share.level_changed', 'share.ended', 'share.expired')),
    subject_type text NOT NULL CHECK (subject_type IN ('share')),
    subject_id uuid NOT NULL,
    other_organization_id uuid,
    at timestamptz NOT NULL
);

CREATE INDEX audit_events_organization_idx ON audit_events (organization_id, at DESC, id DESC);

-- +goose Down
DROP TABLE audit_events;
DROP TABLE shares;

-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- Accounts, organizations and invitations. An account is a person. An organization is the
-- boundary that owns data: later tables carry organization_id. Every account has one personal
-- organization. See decisions/0001-data-model.md.

CREATE TABLE accounts (
    id uuid PRIMARY KEY,
    display_name text NOT NULL,
    locale text NOT NULL DEFAULT 'de',
    state text NOT NULL CHECK (state IN ('active', 'disabled')),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE TABLE organizations (
    id uuid PRIMARY KEY,
    name text NOT NULL,
    kind text NOT NULL CHECK (kind IN ('personal', 'shared')),
    -- The one person of a personal organization. Set for a personal organization and
    -- null for a shared one. The unique index below allows one personal organization
    -- for each account.
    owner_account_id uuid REFERENCES accounts (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT organizations_owner_matches_kind CHECK ((kind = 'personal') = (owner_account_id IS NOT NULL))
);

CREATE UNIQUE INDEX organizations_personal_owner_idx ON organizations (owner_account_id)
    WHERE kind = 'personal';

CREATE TABLE organization_members (
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    account_id uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    role text NOT NULL CHECK (role IN ('owner', 'member')),
    created_at timestamptz NOT NULL,
    PRIMARY KEY (organization_id, account_id)
);

CREATE INDEX organization_members_account_id_idx ON organization_members (account_id);

-- A personal organization has exactly one member: its owner, with the role owner.
-- +goose StatementBegin
CREATE FUNCTION organization_members_check_personal() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    org organizations%ROWTYPE;
BEGIN
    SELECT * INTO org FROM organizations WHERE id = NEW.organization_id;
    IF org.kind = 'personal' AND (NEW.account_id <> org.owner_account_id OR NEW.role <> 'owner') THEN
        RAISE EXCEPTION 'a personal organization has its owner as its only member'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'organization_members_personal_owner';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER organization_members_personal
    BEFORE INSERT OR UPDATE ON organization_members
    FOR EACH ROW EXECUTE FUNCTION organization_members_check_personal();

-- The token of an invitation is random. Only its SHA-256 hash is stored.
CREATE TABLE invitations (
    id uuid PRIMARY KEY,
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    email text NOT NULL CHECK (email <> '' AND email = lower(email)),
    note text NOT NULL DEFAULT '',
    expires_at timestamptz NOT NULL,
    used_at timestamptz,
    used_by_account_id uuid REFERENCES accounts (id),
    revoked_at timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT invitations_used_together CHECK ((used_at IS NULL) = (used_by_account_id IS NULL)),
    CONSTRAINT invitations_expires_after_creation CHECK (expires_at > created_at)
);

CREATE INDEX invitations_email_idx ON invitations (email);

-- +goose Down
DROP TABLE invitations;
DROP TRIGGER organization_members_personal ON organization_members;
DROP FUNCTION organization_members_check_personal();
DROP TABLE organization_members;
DROP TABLE organizations;
DROP TABLE accounts;

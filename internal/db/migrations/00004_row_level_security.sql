-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- Row-level security, the second line of defense of decisions/0001-data-model.md and
-- decisions/0005-sharing.md. The API connects as the role calbridge_api, which owns no table and
-- has no BYPASSRLS. The role must exist before this migration runs: roles belong to the cluster,
-- so the operator creates it. The owner of the tables (the migration role) is not bound by the
-- policies, so foreign key cascades and the security definer functions below see every row.

-- The organization of the transaction. The API sets it with set_config(..., true) for each
-- transaction. Without a setting, and on a pooled connection after an earlier transaction, it is
-- null, so a policy matches no row.
-- +goose StatementBegin
CREATE FUNCTION app_organization_id() RETURNS uuid
LANGUAGE sql STABLE
AS $$ SELECT NULLIF(current_setting('app.organization_id', true), '')::uuid $$;
-- +goose StatementEnd

ALTER TABLE organization_members ENABLE ROW LEVEL SECURITY;
ALTER TABLE shares ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit_events ENABLE ROW LEVEL SECURITY;

CREATE POLICY organization_members_isolation ON organization_members
    FOR ALL
    USING (organization_id = app_organization_id())
    WITH CHECK (organization_id = app_organization_id());

-- Both sides of a share see it and change it (decisions/0005-sharing.md).
CREATE POLICY shares_sides ON shares
    FOR ALL
    USING (from_organization_id = app_organization_id() OR to_organization_id = app_organization_id())
    WITH CHECK (from_organization_id = app_organization_id() OR to_organization_id = app_organization_id());

-- A side reads only its own rows. It may write the mirror row of the other side, because that row
-- names it in other_organization_id. There is no policy for update and delete: the trail is
-- append only.
CREATE POLICY audit_events_read ON audit_events
    FOR SELECT
    USING (organization_id = app_organization_id());
CREATE POLICY audit_events_write ON audit_events
    FOR INSERT
    WITH CHECK (organization_id = app_organization_id() OR other_organization_id = app_organization_id());

-- The accept path finds an offer by its token before the offer is the acting organization's, so
-- two narrow functions run as the owner. The token is the proof.
-- +goose StatementBegin
CREATE FUNCTION lock_share_by_token_hash(p_token_hash bytea) RETURNS SETOF shares
LANGUAGE sql
SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$ SELECT * FROM shares WHERE token_hash = p_token_hash FOR UPDATE $$;
-- +goose StatementEnd

-- The receiving organization is the one of the transaction, never a parameter.
-- +goose StatementBegin
CREATE FUNCTION accept_share(p_id uuid, p_account_id uuid, p_now timestamptz) RETURNS void
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
BEGIN
    IF app_organization_id() IS NULL THEN
        RAISE EXCEPTION 'accept_share needs app.organization_id';
    END IF;
    UPDATE shares
    SET state = 'accepted', to_organization_id = app_organization_id(),
        accepted_by_account_id = p_account_id, accepted_at = p_now, updated_at = p_now
    WHERE id = p_id AND state = 'proposed' AND to_organization_id IS NULL;
END
$$;
-- +goose StatementEnd

REVOKE EXECUTE ON FUNCTION lock_share_by_token_hash(bytea) FROM PUBLIC;
REVOKE EXECUTE ON FUNCTION accept_share(uuid, uuid, timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION lock_share_by_token_hash(bytea) TO calbridge_api;
GRANT EXECUTE ON FUNCTION accept_share(uuid, uuid, timestamptz) TO calbridge_api;

GRANT USAGE ON SCHEMA public TO calbridge_api;
GRANT SELECT, INSERT, UPDATE, DELETE ON accounts, organizations, organization_members, invitations, shares,
    identities, sessions, signin_attempts TO calbridge_api;
GRANT SELECT, INSERT ON audit_events TO calbridge_api;

-- +goose Down
REVOKE ALL ON audit_events FROM calbridge_api;
REVOKE ALL ON accounts, organizations, organization_members, invitations, shares,
    identities, sessions, signin_attempts FROM calbridge_api;
REVOKE USAGE ON SCHEMA public FROM calbridge_api;
REVOKE EXECUTE ON FUNCTION accept_share(uuid, uuid, timestamptz) FROM calbridge_api;
REVOKE EXECUTE ON FUNCTION lock_share_by_token_hash(bytea) FROM calbridge_api;

DROP FUNCTION accept_share(uuid, uuid, timestamptz);
DROP FUNCTION lock_share_by_token_hash(bytea);

DROP POLICY audit_events_write ON audit_events;
DROP POLICY audit_events_read ON audit_events;
DROP POLICY shares_sides ON shares;
DROP POLICY organization_members_isolation ON organization_members;

ALTER TABLE audit_events DISABLE ROW LEVEL SECURITY;
ALTER TABLE shares DISABLE ROW LEVEL SECURITY;
ALTER TABLE organization_members DISABLE ROW LEVEL SECURITY;

DROP FUNCTION app_organization_id();

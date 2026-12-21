-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- Deleting an account. See decisions/0008-account-deletion.md.

-- An invitation that an account redeemed holds the address of that account. It goes with the
-- account.
ALTER TABLE invitations DROP CONSTRAINT invitations_used_by_account_id_fkey;
ALTER TABLE invitations ADD CONSTRAINT invitations_used_by_account_id_fkey
    FOREIGN KEY (used_by_account_id) REFERENCES accounts (id) ON DELETE CASCADE;

-- The time an organization was deleted. The purge of the audit rows that name the deleted
-- organization needs it. The table holds the random ID and a time, nothing else, and has no
-- foreign key: the organization is gone.
CREATE TABLE deleted_organizations (
    id uuid PRIMARY KEY,
    deleted_at timestamptz NOT NULL
);

CREATE INDEX deleted_organizations_deleted_at_idx ON deleted_organizations (deleted_at);

-- The tombstone is written by a trigger of the owner when an organization row is deleted, by any
-- path: the deletion of an account or a cascade. The API role has no right on the table, so it
-- cannot forge a tombstone for an organization that still exists. The time is the time of the
-- transaction, never a value of the caller.
-- +goose StatementBegin
CREATE FUNCTION organizations_write_tombstone() RETURNS trigger
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
BEGIN
    INSERT INTO deleted_organizations (id, deleted_at) VALUES (OLD.id, now()) ON CONFLICT (id) DO NOTHING;
    RETURN OLD;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER organizations_tombstone
    AFTER DELETE ON organizations
    FOR EACH ROW EXECUTE FUNCTION organizations_write_tombstone();

-- Deletes the audit rows that name an organization deleted more than 90 days ago, and then those
-- tombstones. It returns the number of rows removed. The one place that deletes audit rows. The
-- API role calls it, so the function sets the retention itself, which a caller cannot shorten,
-- and it never touches the tombstone of an organization that still exists. The 90 days are
-- account.AuditRetentionAfterDeletion, which a test keeps in step with this function.
-- +goose StatementBegin
CREATE FUNCTION purge_deleted_organizations() RETURNS bigint
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
DECLARE
    audit_rows bigint;
    tombstones bigint;
BEGIN
    DELETE FROM audit_events
    WHERE other_organization_id IN (
        SELECT d.id FROM deleted_organizations d
        WHERE d.deleted_at < now() - interval '90 days'
          AND NOT EXISTS (SELECT 1 FROM organizations o WHERE o.id = d.id));
    GET DIAGNOSTICS audit_rows = ROW_COUNT;
    DELETE FROM deleted_organizations d
    WHERE d.deleted_at < now() - interval '90 days'
      AND NOT EXISTS (SELECT 1 FROM organizations o WHERE o.id = d.id);
    GET DIAGNOSTICS tombstones = ROW_COUNT;
    RETURN audit_rows + tombstones;
END
$$;
-- +goose StatementEnd

REVOKE EXECUTE ON FUNCTION purge_deleted_organizations() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION purge_deleted_organizations() TO calbridge_api;

-- An index for the purge, which finds the audit rows of one deleted organization.
CREATE INDEX audit_events_other_organization_idx ON audit_events (other_organization_id)
    WHERE other_organization_id IS NOT NULL;

-- +goose Down
DROP INDEX audit_events_other_organization_idx;
REVOKE EXECUTE ON FUNCTION purge_deleted_organizations() FROM calbridge_api;
DROP FUNCTION purge_deleted_organizations();
DROP TRIGGER organizations_tombstone ON organizations;
DROP FUNCTION organizations_write_tombstone();
DROP TABLE deleted_organizations;
ALTER TABLE invitations DROP CONSTRAINT invitations_used_by_account_id_fkey;
ALTER TABLE invitations ADD CONSTRAINT invitations_used_by_account_id_fkey
    FOREIGN KEY (used_by_account_id) REFERENCES accounts (id);

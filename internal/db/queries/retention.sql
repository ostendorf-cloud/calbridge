-- SPDX-License-Identifier: Elastic-2.0

-- Owner functions purge closed shares and old audit rows.
-- The one place that deletes audit rows. The audit trail is append only (see audit.sql), with this
-- exception: when an organization was deleted, the audit rows of the other side that name it are
-- purged after a fixed time. The API role cannot delete from audit_events, so the purge is a
-- function of the owner that the migration 00012 grants to it. See decisions/0008-account-deletion.md.

-- Deletes the audit rows of the organizations deleted more than 90 days ago, and then those
-- tombstones. The function sets the time itself. It returns the number of rows removed.
-- name: PurgeDeletedOrganizations :one
SELECT purge_deleted_organizations()::bigint AS removed;

-- name: PurgeShares :one
SELECT purge_shares()::bigint AS removed;

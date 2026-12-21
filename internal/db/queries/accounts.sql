-- SPDX-License-Identifier: Elastic-2.0

-- name: InsertAccount :one
INSERT INTO accounts (id, display_name, locale, state, created_at, updated_at)
VALUES (@id, @display_name, @locale, 'active', @now, @now)
RETURNING id, display_name, locale, state, created_at, updated_at;

-- name: GetAccount :one
SELECT id, display_name, locale, state, created_at, updated_at
FROM accounts
WHERE id = @id;

-- name: InsertPersonalOrganization :one
INSERT INTO organizations (id, name, kind, owner_account_id, created_at, updated_at)
VALUES (@id, @name, 'personal', @owner_account_id, @now, @now)
RETURNING id, name, kind, owner_account_id, created_at, updated_at;

-- name: InsertOrganizationMember :exec
INSERT INTO organization_members (organization_id, account_id, role, created_at)
VALUES (@organization_id, @account_id, @role, @now);

-- name: ListOrganizationsOfAccount :many
SELECT o.id, o.name, o.kind, m.role
FROM organization_members m
JOIN organizations o ON o.id = m.organization_id
WHERE m.account_id = @account_id
ORDER BY o.kind, o.created_at, o.id;

-- name: CountAccounts :one
SELECT count(*) FROM accounts;

-- name: GetPersonalOrganizationOfAccount :one
SELECT id, name
FROM organizations
WHERE owner_account_id = @account_id::uuid AND kind = 'personal';

-- Takes the row lock that serializes the changes of the identities of one account.
-- name: LockAccount :one
SELECT id FROM accounts WHERE id = @id FOR UPDATE;

-- name: UpdateAccountProfile :one
UPDATE accounts
SET display_name = COALESCE(sqlc.narg('display_name')::text, display_name),
    locale = COALESCE(sqlc.narg('locale')::text, locale),
    updated_at = @now::timestamptz
WHERE id = @id
RETURNING id, display_name, locale, state, created_at, updated_at;

-- name: DeleteAccount :execrows
DELETE FROM accounts WHERE id = @id;

-- The cascade removes the members, the shares of both sides and the audit rows of the organization.
-- name: DeletePersonalOrganization :execrows
DELETE FROM organizations
WHERE id = @organization_id AND owner_account_id = @account_id AND kind = 'personal';

-- name: DeleteInvitationsUsedBy :execrows
DELETE FROM invitations WHERE used_by_account_id = @account_id;

-- name: ListInvitationsUsedBy :many
SELECT email, note, created_at, expires_at, used_at
FROM invitations
WHERE used_by_account_id = @account_id
ORDER BY created_at, id;

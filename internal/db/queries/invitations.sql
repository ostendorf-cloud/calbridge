-- SPDX-License-Identifier: Elastic-2.0

-- name: InsertInvitation :one
INSERT INTO invitations (id, token_hash, email, note, expires_at, created_at, updated_at)
VALUES (@id, @token_hash, @email, @note, @expires_at, @now, @now)
RETURNING id, email, note, expires_at, used_at, used_by_account_id, revoked_at, created_at;

-- name: ListInvitations :many
SELECT id, email, note, expires_at, used_at, used_by_account_id, revoked_at, created_at
FROM invitations
ORDER BY created_at DESC, id DESC;

-- The one query that reads an invitation by its token. It locks the row, so two
-- redemptions of one token take turns.
-- name: LockInvitationByTokenHash :one
SELECT id, email, expires_at, used_at, revoked_at
FROM invitations
WHERE token_hash = @token_hash
FOR UPDATE;

-- name: MarkInvitationUsed :exec
UPDATE invitations
SET used_at = @now::timestamptz, used_by_account_id = @account_id, updated_at = @now::timestamptz
WHERE id = @id;

-- Revokes an invitation that is neither used nor revoked. It returns no row for
-- any other invitation.
-- name: RevokeInvitation :one
UPDATE invitations
SET revoked_at = @now::timestamptz, updated_at = @now::timestamptz
WHERE id = @id AND used_at IS NULL AND revoked_at IS NULL
RETURNING id;

-- name: GetInvitation :one
SELECT id, email, note, expires_at, used_at, used_by_account_id, revoked_at, created_at
FROM invitations
WHERE id = @id;

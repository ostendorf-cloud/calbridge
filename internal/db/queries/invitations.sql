-- SPDX-License-Identifier: Elastic-2.0

-- name: InsertInvitation :one
INSERT INTO invitations (id, token_hash, email, note, expires_at, created_at, updated_at)
VALUES (@id, @token_hash, @email, @note, @expires_at, @now, @now)
RETURNING id, email, note, expires_at, used_at, used_by_account_id, revoked_at, created_at;

-- name: MarkInvitationUsed :exec
UPDATE invitations
SET used_at = @now::timestamptz, used_by_account_id = @account_id, updated_at = @now::timestamptz
WHERE id = @id;

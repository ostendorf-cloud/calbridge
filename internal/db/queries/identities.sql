-- SPDX-License-Identifier: Elastic-2.0

-- name: GetIdentityByProviderSubject :one
SELECT id, account_id, provider, subject, email, created_at, last_used_at, issuer
FROM identities
WHERE provider = @provider AND issuer = @issuer AND subject = @subject;

-- name: InsertIdentity :one
INSERT INTO identities (id, account_id, provider, subject, email, created_at, last_used_at, issuer)
VALUES (@id, @account_id, @provider, @subject, @email, @now, @now, @issuer)
RETURNING id, account_id, provider, subject, email, created_at, last_used_at, issuer;

-- name: TouchIdentity :exec
UPDATE identities
SET email = @email, last_used_at = @now::timestamptz
WHERE id = @id;

-- Tells whether an account already has this address: an invitation it used, or an identity.
-- The sign-in uses it to refuse an unknown identity with a known address. It never links.
-- name: ExistsAccountWithEmail :one
SELECT (EXISTS (SELECT 1 FROM invitations WHERE email = @email::text AND used_by_account_id IS NOT NULL)
    OR EXISTS (SELECT 1 FROM identities WHERE email = @email::text))::boolean AS found;

-- name: ListIdentitiesOfAccount :many
SELECT id, provider, email, created_at, last_used_at
FROM identities
WHERE account_id = @account_id
  AND (sqlc.narg('cursor_at')::timestamptz IS NULL
       OR (created_at, id) > (sqlc.narg('cursor_at')::timestamptz, sqlc.narg('cursor_id')::uuid))
ORDER BY created_at, id
LIMIT @row_limit;

-- name: GetIdentityOfAccount :one
SELECT id, account_id, provider, subject, email, created_at, last_used_at, issuer
FROM identities
WHERE id = @id AND account_id = @account_id;

-- name: CountIdentitiesOfAccount :one
SELECT count(*) FROM identities WHERE account_id = @account_id;

-- name: DeleteIdentity :exec
DELETE FROM identities WHERE id = @id AND account_id = @account_id;

-- Every identity of the account, for the export. It holds no subject.
-- name: ListIdentitiesForExport :many
SELECT provider, email, created_at, last_used_at
FROM identities
WHERE account_id = @account_id
ORDER BY created_at, id;

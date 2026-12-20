-- SPDX-License-Identifier: Elastic-2.0

-- name: GetIdentityByProviderSubject :one
SELECT id, account_id, provider, subject, email, created_at, last_used_at
FROM identities
WHERE provider = @provider AND subject = @subject;

-- name: InsertIdentity :one
INSERT INTO identities (id, account_id, provider, subject, email, created_at, last_used_at)
VALUES (@id, @account_id, @provider, @subject, @email, @now, @now)
RETURNING id, account_id, provider, subject, email, created_at, last_used_at;

-- name: TouchIdentity :exec
UPDATE identities
SET email = @email, last_used_at = @now::timestamptz
WHERE id = @id;

-- Tells whether an account already has this address: an invitation it used, or an identity.
-- The sign-in uses it to refuse an unknown identity with a known address. It never links.
-- name: ExistsAccountWithEmail :one
SELECT (EXISTS (SELECT 1 FROM invitations WHERE email = @email::text AND used_by_account_id IS NOT NULL)
    OR EXISTS (SELECT 1 FROM identities WHERE email = @email::text))::boolean AS found;

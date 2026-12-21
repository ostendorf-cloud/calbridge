-- SPDX-License-Identifier: Elastic-2.0

-- name: InsertPasskeyCredential :exec
INSERT INTO passkey_credentials (
    identity_id, public_key, sign_count, transports, aaguid, backup_eligible, backup_state,
    attestation_type, created_at, updated_at
)
VALUES (
    @identity_id, @public_key, @sign_count, @transports, @aaguid, @backup_eligible, @backup_state,
    @attestation_type, @now, @now
);

-- The passkey of a credential ID, with the account it belongs to.
-- name: GetPasskeyCredentialBySubject :one
SELECT i.id AS identity_id, i.account_id, c.public_key, c.sign_count, c.transports, c.aaguid,
       c.backup_eligible, c.backup_state, c.attestation_type
FROM identities i
JOIN passkey_credentials c ON c.identity_id = i.id
WHERE i.provider = 'passkey' AND i.subject = @subject;

-- Every passkey of the account, for the exclude list and the user of a ceremony.
-- name: ListPasskeyCredentialsOfAccount :many
SELECT i.id AS identity_id, i.subject, c.public_key, c.sign_count, c.transports, c.aaguid,
       c.backup_eligible, c.backup_state, c.attestation_type
FROM identities i
JOIN passkey_credentials c ON c.identity_id = i.id
WHERE i.account_id = @account_id AND i.provider = 'passkey'
ORDER BY i.created_at, i.id;

-- name: UpdatePasskeyCredentialUse :exec
UPDATE passkey_credentials
SET sign_count = @sign_count, backup_state = @backup_state, updated_at = @now::timestamptz
WHERE identity_id = @identity_id;

-- name: InsertPasskeyCeremony :exec
INSERT INTO passkey_ceremonies (id, browser_hash, kind, account_id, session_data, created_at, expires_at)
VALUES (@id, @browser_hash, @kind, @account_id, @session_data, @now, @expires_at);

-- Deletes and returns the row, so a ceremony is used once.
-- name: TakePasskeyCeremony :one
DELETE FROM passkey_ceremonies
WHERE browser_hash = @browser_hash
RETURNING id, browser_hash, kind, account_id, session_data, created_at, expires_at;

-- name: DeleteExpiredPasskeyCeremonies :exec
DELETE FROM passkey_ceremonies WHERE expires_at <= @now::timestamptz;

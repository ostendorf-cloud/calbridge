-- SPDX-License-Identifier: Elastic-2.0

-- name: DeleteExpiredConnectAttempts :exec
DELETE FROM connect_attempts WHERE expires_at <= @now::timestamptz;

-- name: InsertConnectAttempt :exec
INSERT INTO connect_attempts (id, browser_hash, state_hash, code_verifier, provider, account_id, created_at, expires_at)
VALUES (@id, @browser_hash, @state_hash, @code_verifier, @provider, @account_id, @now, @expires_at);

-- Deletes and returns the row, so an attempt is used once.
-- name: TakeConnectAttempt :one
DELETE FROM connect_attempts
WHERE browser_hash = @browser_hash
RETURNING id, state_hash, code_verifier, provider, account_id, created_at, expires_at;

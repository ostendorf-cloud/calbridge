-- SPDX-License-Identifier: Elastic-2.0

-- name: InsertSigninAttempt :exec
INSERT INTO signin_attempts (id, browser_hash, state_hash, nonce, code_verifier, invitation_token, provider, link_account_id, created_at, expires_at)
VALUES (@id, @browser_hash, @state_hash, @nonce, @code_verifier, @invitation_token, @provider, @link_account_id, @now, @expires_at);

-- Deletes and returns the row, so an attempt is used once.
-- name: TakeSigninAttempt :one
DELETE FROM signin_attempts
WHERE browser_hash = @browser_hash
RETURNING id, state_hash, nonce, code_verifier, invitation_token, provider, link_account_id, created_at, expires_at;

-- name: DeleteExpiredSigninAttempts :exec
DELETE FROM signin_attempts WHERE expires_at <= @now::timestamptz;

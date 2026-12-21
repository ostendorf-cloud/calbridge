-- SPDX-License-Identifier: Elastic-2.0

-- name: InsertSession :exec
INSERT INTO sessions (id, account_id, token_hash, created_at, last_seen_at, expires_at)
VALUES (@id, @account_id, @token_hash, @now, @now, @expires_at);

-- The one query that finds a session by its token. The account has to be active, and the
-- session neither revoked, past its end nor idle for too long.
-- name: GetActiveSessionByTokenHash :one
SELECT s.id AS session_id, s.last_seen_at, a.id AS account_id, a.display_name, a.locale
FROM sessions s
JOIN accounts a ON a.id = s.account_id
WHERE s.token_hash = @token_hash
  AND a.state = 'active'
  AND s.revoked_at IS NULL
  AND s.expires_at > @now::timestamptz
  AND s.last_seen_at > @idle_since::timestamptz;

-- name: TouchSession :exec
UPDATE sessions SET last_seen_at = @now::timestamptz WHERE id = @id;

-- name: RevokeSession :exec
UPDATE sessions SET revoked_at = @now::timestamptz WHERE token_hash = @token_hash AND revoked_at IS NULL;

-- name: DeleteSessionsOfAccount :execrows
DELETE FROM sessions WHERE account_id = @account_id;

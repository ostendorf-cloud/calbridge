-- API tokens, per docs/adr/0004. Every query here runs inside a WithUser
-- transaction except GetAPITokenByHash. The WHERE clauses on user_id are
-- a second layer next to the table's own row level security policy, the
-- same two layer reasoning calendars.sql records.
--
-- No query here selects token_hash: the hash is written once and read
-- only by the lookup below, so a list or a revoke never carries it.

-- name: CreateAPIToken :one
INSERT INTO api_tokens (user_id, name, scope, token_hash, expires_at)
VALUES ($1, $2, $3, $4, $5)
RETURNING id, user_id, name, scope, expires_at, revoked_at, created_at;

-- name: ListAPITokens :many
SELECT id, user_id, name, scope, expires_at, revoked_at, created_at
FROM api_tokens
WHERE user_id = NULLIF(current_setting('app.user_id', true), '')::uuid
ORDER BY created_at, id;

-- RevokeAPIToken keeps the first revocation time: a second revoke of the
-- same token matches no row, so it reports not found rather than moving
-- the time the token stopped working.
-- name: RevokeAPIToken :one
UPDATE api_tokens
SET revoked_at = $2
WHERE id = $1
  AND user_id = NULLIF(current_setting('app.user_id', true), '')::uuid
  AND revoked_at IS NULL
RETURNING id, user_id, name, scope, expires_at, revoked_at, created_at;

-- LockUserForTokens takes a row lock on the scoped user, so two
-- transactions of one user count and insert their tokens one after the
-- other. The lock is held until the transaction ends.
-- name: LockUserForTokens :one
SELECT id
FROM users
WHERE id = NULLIF(current_setting('app.user_id', true), '')::uuid
FOR UPDATE;

-- CountLiveAPITokens counts the tokens APIToken.Usable accepts at $1:
-- not revoked and expiring after that time.
-- name: CountLiveAPITokens :one
SELECT count(*)
FROM api_tokens
WHERE user_id = NULLIF(current_setting('app.user_id', true), '')::uuid
  AND revoked_at IS NULL
  AND expires_at > $1;

-- GetAPITokenByHash is the one query that runs against the pool with no
-- scope. A request carries a token and no user, so the lookup goes
-- through api_tokens_find_by_hash, a SECURITY DEFINER function that
-- reads this table and nothing else. See db/migrations.
-- name: GetAPITokenByHash :one
SELECT id, user_id, name, scope, expires_at, revoked_at, created_at
FROM api_tokens_find_by_hash(sqlc.arg(token_hash));

-- migrate:up

-- An API token lets a client such as the MCP server act as one user. The
-- secret is 256 random bits, shown once when it is minted, and only its
-- SHA-256 hash is stored here, so a read of this table gives no working
-- token. A slow salted hash would add cost to every request and no
-- protection, because there is no low entropy secret to guess.
--
-- scope says what the token may do: 'read' reaches the read tools and
-- 'write' also reaches the tools that create or change an edge or a grant.
-- expires_at is required: a token without an end date is a credential
-- nobody remembers. A token is revoked by setting revoked_at, never by
-- deleting the row, so the audit log keeps a token to point at.
CREATE TABLE api_tokens (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users (id),
    name text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    scope text NOT NULL CHECK (scope IN ('read', 'write')),
    token_hash bytea NOT NULL UNIQUE CHECK (length(token_hash) = 32),
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    -- Composite, the technique the other user-owned tables use: lets
    -- mcp_audit_log tie a token to the user the row is scoped to.
    CONSTRAINT api_tokens_user_id_id_key UNIQUE (user_id, id)
);

ALTER TABLE api_tokens ENABLE ROW LEVEL SECURITY;
ALTER TABLE api_tokens FORCE ROW LEVEL SECURITY;

CREATE POLICY api_tokens_user_isolation ON api_tokens
    USING (user_id = NULLIF(current_setting('app.user_id', true), '')::uuid)
    WITH CHECK (user_id = NULLIF(current_setting('app.user_id', true), '')::uuid);

-- A request carries a token and no user, so the lookup has to run before
-- any scope exists, and api_tokens is policied on user_id. This is the
-- same bypass users_find_by_email and identities_find_by_provider_subject
-- are, with the same reasoning. It reads api_tokens and nothing else, and
-- it returns the row whatever its state: the caller decides whether the
-- token is expired or revoked, so the clock is not a second copy in SQL.
--
-- EXECUTE is revoked from PUBLIC, and the explicit grant to the
-- application role is what decides who may call it.
CREATE FUNCTION api_tokens_find_by_hash(p_hash bytea)
RETURNS SETOF api_tokens
LANGUAGE sql
SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
    SELECT *
    FROM api_tokens
    WHERE token_hash = p_hash;
$$;

REVOKE EXECUTE ON FUNCTION api_tokens_find_by_hash(bytea) FROM PUBLIC;

-- Every edge or grant an agent creates or changes leaves one row here,
-- written in the transaction of the change itself, so a change with no
-- row cannot commit. The row names the token that acted. It holds no
-- secret and no hash.
--
-- The table is append-only for every role, not only for the application
-- role: a trigger refuses every UPDATE. A privilege list could not say
-- this, because ALTER DEFAULT PRIVILEGES grants UPDATE on a table a later
-- migration adds. The one removal is account deletion, which has to
-- delete the user's rows to delete the user.
CREATE TABLE mcp_audit_log (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users (id),
    token_id uuid NOT NULL,
    action text NOT NULL CHECK (action IN ('create_edge', 'update_edge', 'create_grant', 'update_grant')),
    subject_id uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    -- The token has to be one of this user's own.
    CONSTRAINT mcp_audit_log_user_id_token_id_fkey FOREIGN KEY (user_id, token_id) REFERENCES api_tokens (user_id, id)
);

CREATE INDEX mcp_audit_log_user_id_created_at_idx ON mcp_audit_log (user_id, created_at);

CREATE FUNCTION mcp_audit_log_refuse_update()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION 'mcp_audit_log is append-only'
        USING ERRCODE = 'insufficient_privilege';
END;
$$;

CREATE TRIGGER mcp_audit_log_append_only
    BEFORE UPDATE ON mcp_audit_log
    FOR EACH ROW EXECUTE FUNCTION mcp_audit_log_refuse_update();

ALTER TABLE mcp_audit_log ENABLE ROW LEVEL SECURITY;
ALTER TABLE mcp_audit_log FORCE ROW LEVEL SECURITY;

CREATE POLICY mcp_audit_log_user_isolation ON mcp_audit_log
    USING (user_id = NULLIF(current_setting('app.user_id', true), '')::uuid)
    WITH CHECK (user_id = NULLIF(current_setting('app.user_id', true), '')::uuid);

-- migrate:down

DROP TABLE mcp_audit_log;
DROP FUNCTION mcp_audit_log_refuse_update();
DROP FUNCTION api_tokens_find_by_hash(bytea);
DROP TABLE api_tokens;

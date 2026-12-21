-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- Sign-in: the identities of an account, its sessions and the sign-ins that are under way.
-- See decisions/0003-accounts-identities-organizations.md.

-- An identity is how a person proves who they are to one provider. It belongs to one account
-- and is never merged with another account by e-mail. The e-mail is the address the provider
-- reported at the last sign-in. It is informational and is not a key.
CREATE TABLE identities (
    id uuid PRIMARY KEY,
    account_id uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    provider text NOT NULL CHECK (provider IN ('google', 'microsoft', 'apple', 'passkey')),
    subject text NOT NULL CHECK (subject <> ''),
    email text NOT NULL,
    created_at timestamptz NOT NULL,
    last_used_at timestamptz NOT NULL,
    UNIQUE (provider, subject)
);

CREATE INDEX identities_account_id_idx ON identities (account_id);

-- A session is the server side of the cookie of a signed-in browser. The token is random and
-- only its SHA-256 hash is stored. expires_at is the absolute end of the session.
CREATE TABLE sessions (
    id uuid PRIMARY KEY,
    account_id uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    created_at timestamptz NOT NULL,
    last_seen_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz
);

CREATE INDEX sessions_account_id_idx ON sessions (account_id);

-- A sign-in between its start and its callback. The browser cookie binds the row to the
-- browser that started it, and only the hash of that cookie is stored, like the hash of the
-- state. The code verifier, the nonce and the invitation token are stored in plain text
-- because the callback needs their values. A row lives at most 10 minutes and is deleted on
-- first use.
CREATE TABLE signin_attempts (
    id uuid PRIMARY KEY,
    browser_hash bytea NOT NULL UNIQUE CHECK (octet_length(browser_hash) = 32),
    state_hash bytea NOT NULL CHECK (octet_length(state_hash) = 32),
    nonce text NOT NULL,
    code_verifier text NOT NULL,
    invitation_token text,
    provider text NOT NULL CHECK (provider IN ('google')),
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE signin_attempts;
DROP TABLE sessions;
DROP TABLE identities;

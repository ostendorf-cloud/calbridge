-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A started connect of a calendar account. The state and the PKCE verifier stay on the server
-- because the callback needs their values. The browser holds a random token in its own cookie;
-- the row is found by the hash of that token, so no other browser can finish the attempt. A row
-- lives at most 10 minutes and is deleted on first use. It is not part of signin_attempts, so a
-- sign-in callback never takes a connect attempt.
CREATE TABLE connect_attempts (
    id uuid PRIMARY KEY,
    browser_hash bytea NOT NULL UNIQUE CHECK (octet_length(browser_hash) = 32),
    state_hash bytea NOT NULL CHECK (octet_length(state_hash) = 32),
    code_verifier text NOT NULL,
    provider text NOT NULL CHECK (provider IN ('google', 'microsoft')),
    account_id uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL
);

CREATE INDEX connect_attempts_expires_idx ON connect_attempts (expires_at);

GRANT SELECT, INSERT, DELETE ON connect_attempts TO calbridge_api;

-- +goose Down
REVOKE ALL ON connect_attempts FROM calbridge_api;
DROP TABLE connect_attempts;

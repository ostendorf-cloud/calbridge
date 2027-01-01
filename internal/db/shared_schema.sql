-- SPDX-License-Identifier: Elastic-2.0
-- sqlc input only. These are the columns read from accounts-go v0.9.1-0.20270101004653-ee49ef647143
-- and the completion view installed by the final import.
CREATE SCHEMA accounts_go;
CREATE TABLE accounts_go.accounts (id uuid PRIMARY KEY, email text NOT NULL, updated_at timestamptz NOT NULL);
CREATE TABLE accounts_go.account_profiles (account_id uuid PRIMARY KEY, display_name text, picture bytea, updated_at timestamptz NOT NULL);
CREATE TABLE accounts_go.sessions (token_hash bytea PRIMARY KEY, csrf_hash bytea NOT NULL, revoked_at timestamptz, expires_at timestamptz NOT NULL);
CREATE TABLE accounts_go.invitations (id uuid PRIMARY KEY, email_key text, payload json NOT NULL, created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL, revoked_at timestamptz, issuer_id uuid, scope text, uses integer NOT NULL);
CREATE TABLE accounts_go.invitation_acceptances (invitation_id uuid NOT NULL, account_id uuid, created_at timestamptz NOT NULL);
CREATE TABLE accounts_go.account_deletions (account_id uuid PRIMARY KEY, completed_at timestamptz);
CREATE TABLE accounts_go.oidc_identities (issuer text NOT NULL, subject text NOT NULL, account_id uuid NOT NULL, created_at timestamptz NOT NULL);
CREATE TABLE accounts_go.oidc_identity_emails (issuer text NOT NULL, subject text NOT NULL, email text, updated_at timestamptz NOT NULL);
CREATE TABLE accounts_go.microsoft_identity_imports (account_id uuid NOT NULL, email text, linked_at timestamptz NOT NULL);
CREATE TABLE accounts_go.passkey_credentials (account_id uuid NOT NULL, created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL);
CREATE VIEW public.account_import_complete AS SELECT true AS complete;

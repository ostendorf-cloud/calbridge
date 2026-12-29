-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- Run only during the write pause. Goose records this version in the same
-- transaction. The ordinary migration provider does not include this file.
SELECT pg_advisory_xact_lock(hashtextextended('calbridge.accounts_go', 0));
LOCK TABLE public.accounts, public.identities, public.invitations, public.passkey_credentials,
    public.sessions, public.signin_attempts, public.passkey_ceremonies, public.connect_attempts,
    accounts_go.accounts, accounts_go.invitations, accounts_go.account_deletions IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
DECLARE
    bad uuid[];
BEGIN
    IF EXISTS (SELECT FROM accounts_go.accounts) OR EXISTS (SELECT FROM accounts_go.invitations)
        OR EXISTS (SELECT FROM accounts_go.account_deletions) THEN
        RAISE EXCEPTION 'shared account storage is already populated';
    END IF;
    WITH mapped AS (
        SELECT a.id, lower(btrim(i.email)) AS address,
               count(i.id) OVER (PARTITION BY a.id) AS uses,
               count(*) OVER (PARTITION BY lower(btrim(i.email))) AS owners
        FROM public.accounts a LEFT JOIN public.invitations i ON i.used_by_account_id = a.id
    )
    SELECT array_agg(DISTINCT id ORDER BY id) INTO bad FROM mapped
    WHERE uses <> 1 OR owners <> 1 OR address IS NULL OR address = ''
        OR octet_length(address) > 254 OR address !~ '^[^@[:space:]]+@[^@[:space:]]+[.][^@[:space:]]+$';
    IF bad IS NOT NULL THEN
        RAISE EXCEPTION 'invalid invitation mapping for % accounts: %', cardinality(bad), bad;
    END IF;
    SELECT array_agg(i.id ORDER BY i.id) INTO bad
    FROM public.identities i LEFT JOIN public.passkey_credentials k ON k.identity_id = i.id
    WHERE (i.provider = 'passkey') <> (k.identity_id IS NOT NULL)
        OR (i.provider = 'passkey' AND (i.subject !~ '^[A-Za-z0-9_-]+$' OR length(i.subject) % 4 = 1
            OR k.sign_count > 4294967295 OR octet_length(k.public_key) = 0 OR (k.backup_state AND NOT k.backup_eligible)))
        OR (i.provider = 'microsoft' AND coalesce(current_setting('calbridge.microsoft_client', true), '') = '');
    IF bad IS NOT NULL THEN
        RAISE EXCEPTION 'invalid credentials or missing original Microsoft client for % identities: %', cardinality(bad), bad;
    END IF;
END $$;
-- +goose StatementEnd

INSERT INTO accounts_go.accounts (id, email, email_key, created_at, updated_at, deleted_at)
SELECT a.id, lower(btrim(i.email)), lower(btrim(i.email)), a.created_at, a.updated_at, a.deletion_requested_at
FROM public.accounts a JOIN public.invitations i ON i.used_by_account_id = a.id;

INSERT INTO accounts_go.account_deletions (account_id, requested_at)
SELECT id, deletion_requested_at FROM public.accounts WHERE state = 'deleting';

INSERT INTO accounts_go.account_profiles (id, account_id, display_name, created_at, updated_at)
SELECT uuidv7(), id, display_name, created_at, updated_at FROM public.accounts WHERE display_name <> '';

INSERT INTO accounts_go.oidc_identities (issuer, subject, account_id, created_at)
SELECT CASE provider WHEN 'google' THEN 'https://accounts.google.com'
                     WHEN 'apple' THEN 'https://appleid.apple.com' ELSE issuer END,
       subject, account_id, created_at
FROM public.identities WHERE provider IN ('google', 'apple', 'oidc');

INSERT INTO accounts_go.oidc_identity_emails (id, issuer, subject, email, created_at, updated_at)
SELECT i.id, o.issuer, i.subject, i.email, i.created_at, i.last_used_at
FROM public.identities i JOIN accounts_go.oidc_identities o
ON o.account_id = i.account_id AND o.subject = i.subject AND o.issuer =
    CASE i.provider WHEN 'google' THEN 'https://accounts.google.com'
                    WHEN 'apple' THEN 'https://appleid.apple.com' ELSE i.issuer END
WHERE i.provider IN ('google', 'apple', 'oidc') AND i.email <> '';

INSERT INTO accounts_go.microsoft_identity_imports
    (id, account_id, client_id, subject, email, linked_at, created_at, updated_at)
SELECT uuidv7(), account_id, current_setting('calbridge.microsoft_client'), subject, nullif(email, ''), created_at, now(), now()
FROM public.identities WHERE provider = 'microsoft';

-- Registration has always required user verification (decision 0011).
INSERT INTO accounts_go.passkey_credentials
    (credential_id, account_id, public_key, sign_count, transports, aaguid, backup_eligible,
     backup_state, uv_initialized, attestation_type, created_at, updated_at)
SELECT decode(translate(i.subject, '-_', '+/') || repeat('=', (4 - length(i.subject) % 4) % 4), 'base64'),
       i.account_id, k.public_key, k.sign_count, k.transports, k.aaguid, k.backup_eligible,
       k.backup_state, true, k.attestation_type, k.created_at, k.updated_at
FROM public.identities i JOIN public.passkey_credentials k ON k.identity_id = i.id;

-- +goose StatementBegin
DO $$
BEGIN
    IF (SELECT count(*) FROM accounts_go.accounts) <> (SELECT count(*) FROM public.accounts)
        OR (SELECT count(*) FROM public.identities) <> (SELECT count(*) FROM accounts_go.oidc_identities)
            + (SELECT count(*) FROM accounts_go.microsoft_identity_imports)
            + (SELECT count(*) FROM accounts_go.passkey_credentials)
        OR EXISTS (SELECT FROM accounts_go.passkey_credentials k WHERE NOT EXISTS (
            SELECT FROM public.identities i WHERE i.account_id = k.account_id AND i.provider = 'passkey'
              AND i.subject = translate(encode(k.credential_id, 'base64'), E'+/=\n', '-_'))) THEN
        RAISE EXCEPTION 'account or identity reconciliation failed';
    END IF;
END $$;
-- +goose StatementEnd

UPDATE public.sessions SET revoked_at = now() WHERE revoked_at IS NULL;
UPDATE public.invitations SET revoked_at = now(), updated_at = now()
WHERE used_at IS NULL AND revoked_at IS NULL AND expires_at > now();
DELETE FROM public.signin_attempts;
DELETE FROM public.passkey_ceremonies;
DELETE FROM public.connect_attempts;

-- Expose just the completion flag to the serving role.
CREATE VIEW public.account_import_complete AS
SELECT EXISTS (SELECT FROM public.goose_db_version WHERE version_id = 20261229110600 AND is_applied) AS complete;
GRANT SELECT ON public.account_import_complete TO calbridge_api;

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
    RAISE EXCEPTION 'restore the pre-cutover backup to undo account import';
END $$;
-- +goose StatementEnd

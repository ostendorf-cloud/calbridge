-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
ALTER TABLE identities VALIDATE CONSTRAINT identities_issuer_check;
ALTER TABLE identities DROP CONSTRAINT identities_provider_subject_key,
    ADD CONSTRAINT identities_provider_subject_key UNIQUE USING INDEX identities_with_issuer,
    DROP CONSTRAINT identities_provider_check,
    ADD CONSTRAINT identities_provider_check CHECK (provider IN ('google', 'microsoft', 'apple', 'passkey', 'oidc')) NOT VALID;
ALTER TABLE signin_attempts DROP CONSTRAINT signin_attempts_provider_check,
    ADD CONSTRAINT signin_attempts_provider_check CHECK (provider IN ('google', 'microsoft', 'apple', 'oidc')) NOT VALID;
ALTER TABLE identities VALIDATE CONSTRAINT identities_provider_check;
ALTER TABLE signin_attempts VALIDATE CONSTRAINT signin_attempts_provider_check;

-- +goose Down
LOCK TABLE identities, signin_attempts IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT FROM identities WHERE provider = 'oidc')
        OR EXISTS (SELECT FROM signin_attempts WHERE provider = 'oidc') THEN
        RAISE EXCEPTION 'OpenID Connect identities or attempts remain';
    END IF;
END $$;
-- +goose StatementEnd
CREATE UNIQUE INDEX identities_with_issuer ON identities (provider, issuer, subject);
ALTER TABLE identities DROP CONSTRAINT identities_provider_subject_key,
    ADD CONSTRAINT identities_provider_subject_key UNIQUE (provider, subject),
    DROP CONSTRAINT identities_provider_check,
    ADD CONSTRAINT identities_provider_check CHECK (provider IN ('google', 'microsoft', 'apple', 'passkey'));
ALTER TABLE signin_attempts DROP CONSTRAINT signin_attempts_provider_check,
    ADD CONSTRAINT signin_attempts_provider_check CHECK (provider IN ('google', 'microsoft', 'apple'));

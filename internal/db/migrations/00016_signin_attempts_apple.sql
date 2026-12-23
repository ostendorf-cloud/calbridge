-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The sign-in with Apple. identities.provider allows apple since the first sign-in migration,
-- an attempt needs the same.
ALTER TABLE signin_attempts DROP CONSTRAINT signin_attempts_provider_check;
ALTER TABLE signin_attempts ADD CONSTRAINT signin_attempts_provider_check
    CHECK (provider IN ('google', 'microsoft', 'apple'));

-- +goose Down
DELETE FROM signin_attempts WHERE provider = 'apple';
ALTER TABLE signin_attempts DROP CONSTRAINT signin_attempts_provider_check;
ALTER TABLE signin_attempts ADD CONSTRAINT signin_attempts_provider_check
    CHECK (provider IN ('google', 'microsoft'));

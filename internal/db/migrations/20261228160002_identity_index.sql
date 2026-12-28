-- SPDX-License-Identifier: Elastic-2.0
-- +goose NO TRANSACTION

-- +goose Up
DROP INDEX CONCURRENTLY IF EXISTS identities_with_issuer;
CREATE UNIQUE INDEX CONCURRENTLY identities_with_issuer ON identities (provider, issuer, subject);

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS identities_with_issuer;

-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
ALTER TABLE identities ADD COLUMN issuer text NOT NULL DEFAULT '',
    ADD CONSTRAINT identities_issuer_check CHECK ((provider = 'oidc') = (issuer <> '')) NOT VALID;

-- +goose Down
ALTER TABLE identities DROP COLUMN issuer;

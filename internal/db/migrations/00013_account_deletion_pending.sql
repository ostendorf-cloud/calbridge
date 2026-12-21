-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- Deleting an account in two phases. See decisions/0010-account-deletion-in-two-phases.md.
-- The first phase marks the account and ends its connections. The sync worker removes the copies,
-- and the second phase revokes the tokens and deletes the rows.

ALTER TABLE accounts DROP CONSTRAINT accounts_state_check;
ALTER TABLE accounts ADD CONSTRAINT accounts_state_check CHECK (state IN ('active', 'disabled', 'deleting'));

-- The time the first phase ran. The deadline of the second phase counts from it.
ALTER TABLE accounts ADD COLUMN deletion_requested_at timestamptz;
ALTER TABLE accounts ADD CONSTRAINT accounts_deletion_matches_state
    CHECK ((state = 'deleting') = (deletion_requested_at IS NOT NULL));

-- +goose Down
-- Deletes nothing: an account that waits for its deletion becomes active again.
ALTER TABLE accounts DROP CONSTRAINT accounts_deletion_matches_state;
UPDATE accounts SET state = 'active' WHERE state = 'deleting';
ALTER TABLE accounts DROP COLUMN deletion_requested_at;
ALTER TABLE accounts DROP CONSTRAINT accounts_state_check;
ALTER TABLE accounts ADD CONSTRAINT accounts_state_check CHECK (state IN ('active', 'disabled'));

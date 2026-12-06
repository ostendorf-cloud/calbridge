-- migrate:up

-- Sign-in providers come from the environment now (OIDC_PROVIDERS), so the
-- provider column holds a configured provider name rather than one of a
-- fixed three. The CHECK is the name rule govue's oidc.ValidName enforces:
-- lower case letters and digits in dash separated groups, starting with a
-- letter, at most 32 bytes, and never "callback", which would collide
-- with the callback route. A row whose name could never be configured is
-- still refused here, below the application.
ALTER TABLE identities DROP CONSTRAINT identities_provider_check;

ALTER TABLE identities ADD CONSTRAINT identities_provider_name CHECK (
    provider ~ '^[a-z][a-z0-9]*(-[a-z0-9]+)*$'
    AND octet_length(provider) <= 32
    AND provider <> 'callback'
);

-- An identity is a sign-in method of one account and means nothing
-- without it, so removing the account removes its identities too. The
-- account deletion in internal/storage/postgres still deletes them
-- explicitly, leaf first. This is the one cascade in the schema, and it
-- exists for a path that removes a users row without going through that
-- sequence. Referential actions bypass row level security, so the cascade
-- reaches every identity of the removed account and nothing else.
ALTER TABLE identities DROP CONSTRAINT identities_user_id_fkey;

ALTER TABLE identities ADD CONSTRAINT identities_user_id_fkey
    FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE;

-- migrate:down

-- The restored CHECK refuses every row whose provider is not one of the
-- original three. A rollback with such rows present fails here on
-- purpose: those rows are sign-in methods of real accounts, and removing
-- them is an operator's decision, not a side effect of a rollback.
ALTER TABLE identities DROP CONSTRAINT identities_user_id_fkey;

ALTER TABLE identities ADD CONSTRAINT identities_user_id_fkey
    FOREIGN KEY (user_id) REFERENCES users (id);

ALTER TABLE identities DROP CONSTRAINT identities_provider_name;

ALTER TABLE identities ADD CONSTRAINT identities_provider_check
    CHECK (provider IN ('google', 'microsoft', 'apple'));

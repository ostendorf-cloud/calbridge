-- migrate:up

-- Pin the search_path of the four SECURITY DEFINER functions so the schema
-- lookup order is explicit and pg_temp is searched last. This follows the
-- PostgreSQL manual's guidance for SECURITY DEFINER functions.
--
-- This is a new migration rather than an edit to the four that created
-- the functions: dbmate records a migration by its own name once it has
-- run, so a database that already applied them would never see an edit.
--
-- ALTER FUNCTION changes the setting and nothing else. The function
-- bodies and the privileges stay as they are, so the earlier REVOKE and
-- EXECUTE grants hold unchanged.
ALTER FUNCTION users_find_by_email(text)
    SET search_path = pg_catalog, public, pg_temp;

ALTER FUNCTION identities_find_by_provider_subject(text, text)
    SET search_path = pg_catalog, public, pg_temp;

ALTER FUNCTION grant_counterparties()
    SET search_path = pg_catalog, public, pg_temp;

ALTER FUNCTION edge_owners()
    SET search_path = pg_catalog, public, pg_temp;

-- migrate:down

ALTER FUNCTION edge_owners()
    SET search_path = pg_catalog, public;

ALTER FUNCTION grant_counterparties()
    SET search_path = pg_catalog, public;

ALTER FUNCTION identities_find_by_provider_subject(text, text)
    SET search_path = pg_catalog, public;

ALTER FUNCTION users_find_by_email(text)
    SET search_path = pg_catalog, public;

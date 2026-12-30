-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- +goose StatementBegin
CREATE FUNCTION grant_used_elsewhere(p_grant uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
SELECT EXISTS (
    SELECT 1
    FROM calendar_grants g
    JOIN organizations own ON own.id = g.organization_id
    JOIN accounts me ON me.id = own.owner_account_id AND me.state = 'deleting'
    JOIN calendar_grants o ON o.provider = g.provider
        AND o.provider_account_id = g.provider_account_id
        AND o.organization_id <> g.organization_id AND o.status = 'ok'
    JOIN organizations other ON other.id = o.organization_id
    LEFT JOIN accounts a ON a.id = other.owner_account_id
    WHERE g.id = p_grant AND g.organization_id = app_organization_id()
      AND a.state IS DISTINCT FROM 'deleting')
$$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION grant_used_elsewhere(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION grant_used_elsewhere(uuid) TO calbridge_api;

-- +goose Down
DROP FUNCTION grant_used_elsewhere(uuid);

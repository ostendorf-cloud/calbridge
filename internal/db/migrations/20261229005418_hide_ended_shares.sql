-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
ALTER TABLE shares
    ADD COLUMN hidden_by_from_at timestamptz,
    ADD COLUMN hidden_by_to_at timestamptz,
    ADD CONSTRAINT shares_hidden_from CHECK (hidden_by_from_at IS NULL OR state <> 'accepted') NOT VALID,
    ADD CONSTRAINT shares_hidden_to CHECK (hidden_by_to_at IS NULL OR (state = 'ended' AND to_organization_id IS NOT NULL)) NOT VALID;
ALTER TABLE shares VALIDATE CONSTRAINT shares_hidden_from, VALIDATE CONSTRAINT shares_hidden_to;
GRANT UPDATE (hidden_by_from_at, hidden_by_to_at) ON shares TO calbridge_api;

-- Keep recent offers in the rolling 24-hour limit.
-- +goose StatementBegin
CREATE FUNCTION purge_shares() RETURNS bigint
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp
AS $$
DECLARE
    removed bigint;
BEGIN
    DELETE FROM shares h
    WHERE (h.state = 'ended' OR (h.state = 'proposed' AND h.expires_at <= now()))
      AND NOT EXISTS (SELECT 1 FROM connections c WHERE c.share_id = h.id)
      AND ((h.hidden_by_from_at IS NOT NULL
            AND (h.to_organization_id IS NULL OR h.hidden_by_to_at IS NOT NULL)
            AND h.created_at <= now() - interval '24 hours')
        OR COALESCE(h.ended_at, h.expires_at) <= now() - interval '90 days');
    GET DIAGNOSTICS removed = ROW_COUNT;
    RETURN removed;
END
$$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION purge_shares() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION purge_shares() TO calbridge_api;

-- +goose Down
DROP FUNCTION purge_shares();
REVOKE UPDATE (hidden_by_from_at, hidden_by_to_at) ON shares FROM calbridge_api;
ALTER TABLE shares DROP CONSTRAINT shares_hidden_from, DROP CONSTRAINT shares_hidden_to,
    DROP COLUMN hidden_by_from_at, DROP COLUMN hidden_by_to_at;

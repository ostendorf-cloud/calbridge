-- SPDX-License-Identifier: Elastic-2.0

-- Every query here names an organization in its WHERE clause, except the two of the accept path:
-- LockShareByTokenHash and AcceptShare. They go through the narrow security definer functions of
-- migration 00004, because row-level security hides the offer from the receiving side until it
-- accepts. The token is the proof there. The test TestEveryQueryNamesAnOrganization in
-- internal/share enforces it.

-- True when the account is an active member of the organization.
-- name: IsActiveMember :one
SELECT EXISTS (
    SELECT 1
    FROM organization_members m
    JOIN accounts a ON a.id = m.account_id
    WHERE m.organization_id = @organization_id AND m.account_id = @account_id AND a.state = 'active'
) AS is_member;

-- Serializes the limit checks of one organization.
-- name: LockOrganization :one
SELECT id FROM organizations WHERE id = @organization_id FOR UPDATE;

-- name: CountOpenOffers :one
SELECT count(*) FROM shares
WHERE from_organization_id = @organization_id AND state = 'proposed' AND expires_at > @now::timestamptz;

-- name: CountAcceptedShares :one
SELECT count(*) FROM shares
WHERE state = 'accepted' AND (from_organization_id = @organization_id OR to_organization_id = @organization_id);

-- name: CountOffersSince :one
SELECT count(*) FROM shares
WHERE from_organization_id = @organization_id AND created_at > @since::timestamptz;

-- name: InsertShare :one
INSERT INTO shares (
    id, from_organization_id, to_email, level, state, token_hash, expires_at,
    proposed_by_account_id, created_at, updated_at
)
VALUES (@id, @organization_id, @to_email, @level, 'proposed', @token_hash, @expires_at, @account_id, @now, @now)
RETURNING id;

-- The projection one side sees, the newest first, one page after the keyset cursor (created_at, id). The
-- other side's name, never its data. The address of the offer is shown to the offering side only.
-- name: ListSharesForOrganizationPage :many
SELECT s.id, s.source_calendar_id, COALESCE(share_status(s.id), '')::text AS sync_status,
       share_source_gone(s.id)::boolean AS source_gone,
       EXISTS (SELECT 1 FROM connections x JOIN calendars t ON t.id = x.target_calendar_id
               WHERE x.share_id = s.id AND x.organization_id = @organization_id AND t.gone_at IS NOT NULL)::boolean AS target_gone,
       COALESCE((SELECT c.id::text FROM connections c WHERE c.share_id = s.id AND c.organization_id = @organization_id), '')::text AS linked_id, s.level, s.state, s.expires_at, s.created_at, s.accepted_at, s.ended_at,
       (s.from_organization_id = @organization_id)::boolean AS is_offering_side,
       CASE WHEN s.from_organization_id = @organization_id THEN s.to_email ELSE '' END::text AS to_email,
       COALESCE(o.name, '')::text AS other_name
FROM shares s
LEFT JOIN organizations o ON o.id = CASE WHEN s.from_organization_id = @organization_id
                                         THEN s.to_organization_id ELSE s.from_organization_id END
WHERE (s.from_organization_id = @organization_id OR s.to_organization_id = @organization_id)
  AND (@include_hidden::boolean OR CASE WHEN s.from_organization_id = @organization_id
       THEN s.hidden_by_from_at IS NULL ELSE s.hidden_by_to_at IS NULL END)
  AND (sqlc.narg('cursor_at')::timestamptz IS NULL OR (s.created_at, s.id) < (sqlc.narg('cursor_at')::timestamptz, sqlc.narg('cursor_id')::uuid))
ORDER BY s.created_at DESC, s.id DESC
LIMIT @row_limit;

-- name: GetShareForOrganization :one
SELECT s.id, s.source_calendar_id, COALESCE(share_status(s.id), '')::text AS sync_status,
       share_source_gone(s.id)::boolean AS source_gone,
       EXISTS (SELECT 1 FROM connections x JOIN calendars t ON t.id = x.target_calendar_id
               WHERE x.share_id = s.id AND x.organization_id = @organization_id AND t.gone_at IS NOT NULL)::boolean AS target_gone,
       COALESCE((SELECT c.id::text FROM connections c WHERE c.share_id = s.id AND c.organization_id = @organization_id), '')::text AS linked_id, s.level, s.state, s.expires_at, s.created_at, s.accepted_at, s.ended_at,
       (s.from_organization_id = @organization_id)::boolean AS is_offering_side,
       CASE WHEN s.from_organization_id = @organization_id THEN s.to_email ELSE '' END::text AS to_email,
       COALESCE(o.name, '')::text AS other_name
FROM shares s
LEFT JOIN organizations o ON o.id = CASE WHEN s.from_organization_id = @organization_id
                                         THEN s.to_organization_id ELSE s.from_organization_id END
WHERE s.id = @id AND (s.from_organization_id = @organization_id OR s.to_organization_id = @organization_id);

-- name: LockShareForOrganization :one
SELECT id, from_organization_id, to_organization_id, source_calendar_id, level, state, expires_at
FROM shares
WHERE id = @id AND (from_organization_id = @organization_id OR to_organization_id = @organization_id)
FOR UPDATE;

-- Accept reads an offer by its token, and the token is the proof. The function of migration 00004
-- locks the row, so two acceptances of one token take turns.
-- name: LockShareByTokenHash :one
SELECT id, from_organization_id, to_organization_id, state, expires_at
FROM lock_share_by_token_hash(@token_hash);

-- Accepts the offer for the organization of the transaction (app.organization_id), which the
-- function of migration 00004 reads itself. It changes the row only while it is an open offer.
-- name: AcceptShare :exec
SELECT accept_share(@id::uuid, @account_id::uuid, @now::timestamptz);

-- Only the offering side changes the level.
-- name: UpdateShareLevel :execrows
UPDATE shares
SET level = @level, updated_at = @now::timestamptz
WHERE id = @id AND from_organization_id = @organization_id AND state IN ('proposed', 'accepted');

-- name: EndShare :execrows
UPDATE shares
SET state = 'ended', ended_at = @now::timestamptz, ended_by_account_id = @account_id, updated_at = @now::timestamptz
WHERE id = @id AND (from_organization_id = @organization_id OR to_organization_id = @organization_id)
  AND state <> 'ended';

-- The shares of the organization that are not ended, for the deletion of the account.
-- name: LockOpenSharesForOrganization :many
SELECT id, from_organization_id, to_organization_id, state
FROM shares
WHERE (from_organization_id = @organization_id OR to_organization_id = @organization_id)
  AND state <> 'ended'
ORDER BY created_at, id
FOR UPDATE;

-- name: BindShare :execrows
UPDATE shares h SET source_calendar_id = @source_calendar_id, updated_at = @now
WHERE h.id = @id AND h.from_organization_id = @organization_id AND h.source_calendar_id IS NULL
  AND (h.state = 'accepted' OR (h.state = 'proposed' AND h.expires_at > @now))
  AND EXISTS (SELECT 1 FROM calendars c WHERE c.organization_id = h.from_organization_id
              AND c.tracked AND c.gone_at IS NULL AND c.id = @source_calendar_id);

-- name: ApplyShare :exec
SELECT apply_share(@id::uuid, @organization_id::uuid);

-- name: HideShares :execrows
UPDATE shares
SET hidden_by_from_at = CASE WHEN from_organization_id = @organization_id THEN COALESCE(hidden_by_from_at, @now::timestamptz) ELSE hidden_by_from_at END,
    hidden_by_to_at = CASE WHEN to_organization_id = @organization_id THEN COALESCE(hidden_by_to_at, @now::timestamptz) ELSE hidden_by_to_at END
WHERE ((from_organization_id = @organization_id AND hidden_by_from_at IS NULL)
    OR (to_organization_id = @organization_id AND hidden_by_to_at IS NULL))
  AND (sqlc.narg('id')::uuid IS NULL OR id = sqlc.narg('id'))
  AND ((state = 'ended' AND source_calendar_id IS NULL)
    OR (state = 'proposed' AND expires_at <= @now));

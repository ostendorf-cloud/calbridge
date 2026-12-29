-- SPDX-License-Identifier: Elastic-2.0

-- Every query here names an organization in its WHERE clause, except GetPushChannel,
-- ListPushChannelsOfResources and ClaimChannelGrant, which call functions that read any organization as the owner of the tables.
-- The webhook knows no organization before the lookup, and the keeper picks the next grant of any
-- organization.

-- The channel of a notification, with the hash of its token. See the migration.
-- name: GetPushChannel :one
SELECT * FROM push_channel(@id::uuid);

-- name: InsertPushChannel :exec
INSERT INTO push_channels (
    id, organization_id, calendar_id, provider, provider_resource_id, token_hash, expires_at, renew_at, created_at
)
VALUES (@id, @organization_id, @calendar_id, @provider, @provider_resource_id, @token_hash, @expires_at, @renew_at, @created_at);

-- name: DeletePushChannel :exec
DELETE FROM push_channels WHERE id = @id AND organization_id = @organization_id;

-- The channels of a provider with one of the resource IDs, with the hashes of their tokens. See
-- the migration.
-- name: ListPushChannelsOfResources :many
SELECT * FROM push_channels_of_resources(@provider::text, @resource_ids::text[]);

-- A renewal moves the end. The channel, its resource ID and its token stay.
-- name: RenewPushChannel :exec
UPDATE push_channels SET expires_at = @expires_at, renew_at = @renew_at
WHERE id = @id AND organization_id = @organization_id;

-- The provider asked for a renewal before it is due.
-- name: MarkPushChannelDue :exec
UPDATE push_channels SET renew_at = @renew_at WHERE id = @id AND organization_id = @organization_id;

-- The channels of the calendars of a grant, with the ID the provider knows the calendar by.
-- name: ListPushChannelsOfGrant :many
SELECT ch.id, ch.calendar_id, c.provider_calendar_id, ch.provider_resource_id, ch.expires_at, ch.renew_at, ch.created_at
FROM push_channels ch
JOIN calendars c ON c.id = ch.calendar_id AND c.organization_id = ch.organization_id
WHERE c.grant_id = @grant_id AND ch.organization_id = @organization_id
ORDER BY ch.created_at, ch.id;

-- The calendars of a grant that are worth a channel: tracked, and the source of an active connection.
-- name: ListWatchableCalendarsOfGrant :many
SELECT c.id, c.provider_calendar_id
FROM calendars c
WHERE c.grant_id = @grant_id AND c.organization_id = @organization_id AND c.tracked AND c.gone_at IS NULL
  AND (EXISTS (
      SELECT 1 FROM connections n
      WHERE n.source_calendar_id = c.id AND n.organization_id = c.organization_id AND n.state = 'active'
  ) OR EXISTS (
      SELECT 1 FROM shares h
      WHERE h.from_organization_id = c.organization_id AND h.source_calendar_id = c.id
        AND h.state = 'accepted' AND shared_source_active(h.id)
  ))
ORDER BY c.created_at, c.id;

-- The next grant of the provider that is ok and has channel work, locked until the transaction ends. See the
-- migration.
-- name: ClaimChannelGrant :one
SELECT * FROM claim_channel_grant(@skip::uuid[], @now::timestamptz, @provider::text);

-- The channels of the organization with the grant and the IDs the provider knows them by.
-- name: ListPushChannelsOfOrganization :many
SELECT ch.id, c.grant_id, c.provider_calendar_id, ch.provider_resource_id
FROM push_channels ch
JOIN calendars c ON c.id = ch.calendar_id AND c.organization_id = ch.organization_id
WHERE ch.organization_id = @organization_id
ORDER BY ch.created_at, ch.id;

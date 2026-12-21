---
status: accepted
date: 2026-12-20
---

# 0001 Data model

## Context

calbridge keeps calendar data of several people and may open to the public later. The model has to separate data from the first migration, and it has to hold no event content. The later tables are fixed here, so the follow-up tasks do not decide them again.

## Options

- One owner per row, the account. Sharing between two people then needs rows with two owners.
- One owner per row, an organization. An account is a person and belongs to organizations. Sharing a family calendar becomes a membership.

## Decision

An organization is the boundary that owns data. Every later data table has `organization_id uuid not null references organizations on delete cascade`. An account is a person. It belongs to organizations through `organization_members` as `owner` or `member`. Every account gets one personal organization when its invitation is redeemed, with the account as its only member. No screen shows organizations yet.

IDs are UUIDv7, set by the application. Times are `timestamptz`, set by the application. No table stores event content.

**Created by migration 00001**

- `accounts`: `id`, `display_name`, `locale`, `state` (`active`, `disabled`), `created_at`, `updated_at`.
- `organizations`: `id`, `name`, `kind` (`personal`, `shared`), `owner_account_id` (set for a personal one), `created_at`, `updated_at`. One personal organization for each account is a unique index.
- `organization_members`: `organization_id`, `account_id`, `role` (`owner`, `member`), `created_at`. A trigger lets a personal organization hold only its owner.
- `invitations`: `id`, `token_hash` (SHA-256 of 32 random bytes), `email` (lower case), `note`, `expires_at`, `used_at`, `used_by_account_id`, `revoked_at`, `created_at`, `updated_at`. It has no `organization_id`: an invitation exists before the account.

**Later tables, by task. Fields are fixed here.**

- `identities` (sign-in): `id`, `account_id`, `kind` (`google`, `microsoft`, `apple`, `passkey`), `subject` (the stable ID of the provider), `email` (verified at the last sign-in, for display and for the rule that identities are never merged by e-mail), `created_at`, `last_used_at`. Unique `(kind, subject)`.
- `sessions` (sign-in): `id`, `token_hash`, `account_id`, `created_at`, `last_used_at`, `expires_at`.
- `calendar_grants` (a provider account connected for calendar access): `id`, `organization_id`, `connected_by_account_id`, `provider`, `provider_account_id`, `provider_email`, `scopes`, `credential_ciphertext`, `credential_nonce`, `credential_key_id`, `status` (`ok`, `needs_attention`), `status_reason` (a code, never provider text), `created_at`, `updated_at`.
- `calendars`: `id`, `organization_id`, `grant_id`, `provider_calendar_id`, `display_name`, `color`, `access_role` (`owner`, `writer`, `reader`), `tracked`, `created_at`.
- `calendar_sync_state`: `calendar_id`, `organization_id`, `sync_token_ciphertext`, `sync_token_nonce`, `sync_token_key_id`, `last_synced_at`, `last_error_code`, `events_in_window` (a count only).
- `connections` (one direction): `id`, `organization_id`, `source_calendar_id`, `target_calendar_id`, `level` (`busy`, `title`, `details`), `state` (`active`, `paused`, `ending`), `created_by_account_id`, `created_at`, `updated_at`.
- `connection_rules`: `id`, `organization_id`, `connection_id`, `position`, `match` (a document over title, calendar and time, never copied), `action` (`skip`, `busy`, `title`, `details`).
- `copies`: `id`, `organization_id`, `connection_id`, `source_instance_key`, `target_event_id`, `content_hash`, `state` (`synced`, `needs_attention`, `removing`), `needs_attention_since`, `created_at`, `updated_at`. The mapping holds no title, description, location or attendees. `content_hash` is a hash of the mapped fields and cannot be reversed.
- `shares`: `id`, `connection_id`, `from_organization_id`, `to_organization_id`, `state` (`proposed`, `accepted`, `ended`), `proposed_by_account_id`, `accepted_by_account_id`, `created_at`, `updated_at`. A connection between two organizations needs an accepted share from both sides.
  Amended by [0005](0005-sharing.md): `connection_id` is nullable, and `level`, `to_email`, `token_hash`, `expires_at`, `accepted_at`, `ended_at` and `ended_by_account_id` are added.
- `audit_events`: `id`, `organization_id`, `actor_account_id`, `action`, `subject_type`, `subject_id`, `other_organization_id`, `at`. Append only: no update or delete query exists. It never holds event content or provider tokens.

The marker in a target calendar holds an opaque copy ID only, never data of the source.

**Credentials.** A credential and a sync token are encrypted with AES-256-GCM with a fresh nonce for each row. The key ID names the key, so keys rotate. The associated data is the organization ID, the row ID and the purpose.

**Row-level security** is the second line of defense, added by a follow-up task. Each query takes `organization_id` in its `WHERE` clause. Every table with an `organization_id` column also gets a policy `organization_id = current_setting('app.organization_id')::uuid`. The API sets `app.organization_id` per transaction and its database role is not the owner and has no `BYPASSRLS`. A test fails when a table with that column has no policy.

## Consequences

- A shared organization, like a family, needs no migration of the data tables.
- Sign-in and invitation tables are the only ones without `organization_id`, so they are the only ones outside row-level security.
- Deleting an account removes its personal organization and, by cascade, its data. Deletion and export: see [0008](0008-account-deletion.md).

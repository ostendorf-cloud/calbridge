---
status: superseded
superseded_by: 0010
date: 2026-12-21
---

# 0008 Account deletion and export

## Context

Decision 0001 leaves account deletion and export as a follow-up. A person must be able to take their data and to have it deleted. Sharing (0005) writes audit rows for both sides of a share, so deleting one side must settle what the other side keeps. The first part deletes and exports what the account itself holds: `accounts`, `organizations`, `organization_members`, `invitations`, `shares`, `audit_events`, `identities`, `sessions` and `signin_attempts`. Calendar accounts, calendars, connections and copies exist, but removing the copies from target calendars and revoking provider tokens is a later step.

## Decision

- **Deletion runs in one transaction.** `account.Service.Delete` takes these steps in this order:
  1. Set the organization for row-level security, then lock the personal organization and the account row. An offer locks the organization first, so a parallel offer waits and then finds the organization gone. An unknown or deleted account is `ErrNotFound`.
  2. Refuse with `ErrConnected` while the organization has a calendar account (`calendar_grants`) or a copy. Deleting those rows would leave the copies in the target calendars and the provider tokens valid.
  3. End every share of the personal organization that is not ended, with `share.EndAll`. Each end writes the `share.ended` audit rows of both sides, as `share.Service.End` does. The deleted account is the actor.
  4. Delete the personal organization. The cascade removes its members, its shares of both sides and its own audit rows. A trigger of the owner writes the tombstone `deleted_organizations (id, deleted_at)`: the random ID and the time of the database, nothing else. It fires for every deletion of an organization, so the API role never writes a tombstone itself.
  5. Delete the invitations the account redeemed. They hold its e-mail address. The foreign key `invitations.used_by_account_id` cascades as a second line.
  6. Delete the account. Its identities, sessions and sign-ins under way go with it by cascade. The audit rows of the other side that name it as actor get a null actor.
- **What remains.** The audit rows of the other side of a share: its own `share.offered`, `share.accepted`, `share.level_changed` and the new `share.ended` row. They name the deleted organization by its random ID and show no name and no actor. The share row is gone from the list of the other side, so the audit row is the record that the share ended. The tombstone remains until the last of those rows is purged.
- **Retention: 90 days after the deletion.** The owner chose "keep, then purge after a fixed time" and named no period. The period is set in the SQL function `purge_deleted_organizations` (migration 00012), which the purge uses. `account.AuditRetentionAfterDeletion` repeats it in Go, and `TestPurge` ages the tombstones by that constant, so the test fails when the two differ. The privacy page of simon-ostendorf.de, which lives in another repository, states the number. To change the retention, write a new migration that replaces the function, change the constant and change the page.
- **Purge.** `Service.PurgeDeleted` calls the function `purge_deleted_organizations`, which takes no argument and sets the retention of 90 days itself. It deletes the audit rows whose `other_organization_id` has a tombstone older than that and no live organization, and then those tombstones, in one transaction. A caller cannot shorten the retention, and a tombstone of an organization that still exists is ignored. The API role cannot delete audit rows, so the function runs as the owner and the migration grants it to the API role. The API role has no right on the table `deleted_organizations`. `serve` runs it once at start and then every hour, and logs the count. A failure is logged and does not stop the server. Several servers can run it.
- **Exception to "append only".** The audit trail has no update and no delete query in `audit.sql`. The purge is the one exception. The call is in `retention.sql`, apart from `audit.sql`, and nothing else deletes audit rows. An index on `other_organization_id` keeps the purge from scanning the table.
- **Export.** `Service.Export` returns one JSON document, read in one read-only transaction at the isolation level repeatable read so its parts match. The format is `calbridge-account-export`, `version` 1, and holds: the account, its organizations with the role, its identities (provider and address, never the subject), the invitations it redeemed, its shares as its personal organization sees them (with `to_email` for its own offers) and every audit entry of its personal organization, all pages. It never holds a token hash, an audit row of the other side or an account ID of another person.
- **No endpoint yet.** The operator runs both through `calbridge-server account export ID` and `calbridge-server account delete ID --yes`. An endpoint follows with the web app.
- **Logs** hold IDs and counts only, never a name or an address.

## What the follow-up adds

A follow-up task extends `Delete` and `Export` and raises the export `version` to 2:

- Remove the copies from target calendars, retried until done, before the rows go.
- Revoke the provider tokens.
- Delete and export calendar accounts, calendars, connections and copies, and lift the refusal with `ErrConnected`.

A test walks `pg_constraint` for every foreign key to `accounts` or `organizations` and counts the rows that still hold the account or its organization. A table that a later migration adds is checked without a change to that test.

## Open points

- **Shared organizations.** None can be created yet. The task that adds them must decide what happens to a shared organization when one of its members is deleted. Deleting the account removes its memberships only.
- **Offers to the address of the account.** An offer of another organization that nobody accepted keeps the address it was sent to, which the sender typed. Deletion does not reach it, because the offer belongs to the sender. It expires and the sender can end it.
- **Row-level security** binds the API role. Deletion and export set the personal organization for the transaction. The cascades of the foreign keys run as the owner of the tables and see every row. The export lists the organizations through the memberships of the personal organization, so a shared organization shows only once the export sets more than one.

## Consequences

- The privacy page names the retention of 90 days and the tombstone.
- A deletion cannot be undone.
- Accepting an offer locks the share before the organization, so an accept by the same account at the same moment as its deletion can end in a deadlock that PostgreSQL resolves by aborting one transaction. `Delete` runs again then.

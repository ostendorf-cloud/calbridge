---
status: accepted
date: 2026-12-21
---

# 0010 Account deletion in two phases

## Context

Decision 0008 deletes the rows of an account in one transaction and refuses with `ErrConnected` while the account has a calendar account or a copy. Copies live in target calendars at a provider, and the credentials of the calendar accounts are tokens at a provider. Deleting the rows would leave both behind. This record adds what 0008 named as a follow-up and replaces it. The sync engine already removes the copies of an ending connection and retries what fails (decision 0006, `ending` → `Engine.End` → `DeleteEndedConnection`).

## Decision

- **Two phases through the sync worker.**
  1. `account.Service.Delete` is the first phase. In one transaction, with the lock order of 0008 (organization, then account), it checks the account. An account without a calendar account is deleted at once, as in 0008, and `Delete` returns `pending = false`. Otherwise it sets the state `deleting` and `deletion_requested_at`, deletes the sessions of the account and sets every connection of its personal organization to `ending`. It returns `pending = true`. A second call for an account that waits changes nothing. Sign-in refuses a state other than `active`, so the account cannot sign in again.
  2. `account.Service.FinishDeletions` is the second phase. The sync worker calls it at the end of every tick, after the sweep. For each account that waits, oldest first, it skips the account while connections remain, because the worker is still removing the copies. Then it stops the push channels of the grants, revokes the tokens and runs the deletion transaction. Calls to providers run outside any transaction.
- **The deletion transaction** takes the steps of 0008 and one more before them: with the account `deleting`, it checks that no connection remains. The steps are: end the shares with `share.EndAll`, delete the personal organization (the cascade removes calendar accounts, calendars, sync state, connections, copies and push channels), delete the redeemed invitations and delete the account. Several servers may run the second phase at once: the transaction locks, and an account that another server finished counts as done.
- **Deadline of 7 days.** `account.DeletionDeadline` is 7 days from the first phase. It covers both waits. A token that cannot be revoked is tried again on every tick. A target calendar that refuses for good, for example when its grant needs a new sign-in, would block the deletion for ever. After the deadline the transaction runs anyway. It deletes the rows of the copies and connections that are left first, because the key from copies to connections is `RESTRICT`. The events stay in the target calendar. The log line `account deleted` says how many copies were left (`copies_left`) and how many grants were not revoked (`grants_not_revoked`). The log names grants by ID and the reason by code only.
- **No state for each grant.** The second phase revokes every grant again on each try. A token that is revoked already counts as revoked: Google answers `invalid_token`. A grant that needs a new sign-in has nothing to revoke. The state of the deletion is the row of the account.
- **Revoking.** `connector.Revoker` is an optional interface of a connector, with one call, `Revoke(ctx, cred)`. Only Google implements it, with `https://oauth2.googleapis.com/revoke`. Microsoft identity platform v2 has no call that revokes a refresh token, and iCloud holds an app-specific password that only the person can revoke at appleid.apple.com. For both, the documentation tells the person where to remove the access. A grant whose provider has no connector configured counts as not revoked until the deadline.
- **Push channels** of Google are stopped before the revoke, best effort. A failure is logged and does not hold the deletion back, because a channel expires by itself.
- **Needs the server.** The second phase runs in the sync worker, so it finishes only while `calbridge-server serve` runs with the connectors of the grants configured. The command `account delete` prints `deletion started` for an account that waits and `deleted` for one that is gone. It does not wait.
- **Export, `version` 2.** In the same read-only transaction at the isolation level repeatable read, after the parts of version 1, the export lists `calendar_accounts` (ID, provider, address, scopes, state and reason, times), `calendars` (ID, calendar account, name, color, access role, tracked, time) and `connections` (ID, source and target calendar, level, state, times). It holds no credential, no sync token, no ID of the provider account, no push channel and no copy: a copy holds IDs and a hash and no content.

## What stays from 0008

- **Retention of 90 days** for the audit rows of the other side of a share, the tombstone `deleted_organizations`, the purge `purge_deleted_organizations` and `account.AuditRetentionAfterDeletion`. The deletion transaction writes the tombstone when the organization goes, so the 90 days count from the second phase.
- **The export** of version 1: the account, organizations, identities (never the subject), invitations, shares and audit entries, and never a token hash, an audit row of the other side or an account ID of another person.
- **The command line** `calbridge-server account export ID` and `account delete ID --yes`, and no HTTP endpoint until the web app.
- **Logs** hold IDs and counts only, never a name or an address.
- The test that walks `pg_constraint` for every foreign key to `accounts` or `organizations`. Its fixture has rows in every table that holds calendar data.

## Open points

- **Shared organizations.** None can be created yet. The task that adds them must decide what happens to a shared organization when one of its members is deleted, and what happens to a grant or a connection that the deleted account created in someone else's organization (`connected_by_account_id` and `created_by_account_id` are `SET NULL`). Deleting the account removes its memberships only.
- **Offers to the address of the account** stay as in 0008: an offer of another organization that nobody accepted keeps the address the sender typed. It expires and the sender can end it.
- **The privacy page** in the other repository states the retention and, with this record, that deletion takes up to 7 days. That is the owner's job.

## Consequences

- An account that has calendar accounts is gone after a few ticks of the worker, and after 7 days at most.
- A deletion that waits can be seen in the state `deleting` of the account. Nothing cancels it.
- After the deadline, copies can stay in a target calendar. The person removes them there.
- A person who connected Microsoft or iCloud removes the access of calbridge at the provider after the deletion.

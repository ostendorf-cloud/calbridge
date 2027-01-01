---
status: accepted
date: 2026-12-20
---

# 0005 Sharing between accounts

## Context

One person offers a part of their calendars to another person, for example the work and the private calendar to their partner. Decision 0001 fixes the tables `shares` and `audit_events`. Sign-in, calendars, connections and the sync engine do not exist yet, so this record settles the service layer that comes first and amends 0001 where the first design cannot be built yet.

## Decision

- **Offer by e-mail address.** An organization offers a share to an address. The answer of the offer is the same whether the address has an account or not. No answer reveals whether an account exists.
- **Accept by token.** An offer carries a random token. Only its SHA-256 hash is stored, as for an invitation. The e-mail holds the link `APP_URL/shares/accept#<token>`. Whoever accepts must be an active account. Their personal organization becomes `to_organization_id`. A token that is unknown, used, ended or expired gives one error.
- **Level.** `busy`, `title` or `details`, held on the share until connections exist. Only the offering side changes it, while the share is `proposed` or `accepted`. The receiving side can only accept or end. A `proposed` offer has no receiving side yet, so the addressee declines by ignoring the mail and the offer expires, and the offering side can withdraw it by ending it.
- **End.** Either side ends a share. Ending an ended share succeeds and changes nothing. Until the sync wiring exists, ending changes the state only. The sync wiring task adds the calendar binding and the removal of the copies.
- **Several shares between one pair** are allowed. The owner's case, two calendars to one partner with different levels, is two shares.
- **Expiry.** An offer is valid for the configured time, 14 days by default. A `proposed` share past `expires_at` is shown as `expired`. The state in the table stays `proposed`. An expired offer does not count against the limit of open offers and cannot be accepted.
- **Limits** count for the acting organization, which is the personal organization of the account for now. The defaults are 10 open offers, 20 accepted shares and 5 offers sent in 24 hours. The operator sets them in configuration. A check locks the organization row before it counts, so parallel offers cannot pass a limit.
- **Audit entries are written once for each side.** Every action writes a row with `organization_id` of the offering side and one with `organization_id` of the receiving side, once that side is known. Each row names the other side in `other_organization_id`. Each side reads only its own rows. The actions are `share.offered`, `share.accepted`, `share.level_changed`, `share.ended` and `share.expired`. The rows hold no event content.
- **What the other side sees** is a fixed projection: the name of the other organization, level, state, times and, for the offering side only, the address the offer went to. It never sees event content or the audit rows of the other side. The offer email alone may show the recipient the bound calendar’s name before acceptance. The page and API may show it only after acceptance.
- **Scoping.** Every query names an organization in its `WHERE` clause, except the two of the accept path: `LockShareByTokenHash`, which reads an offer by its token, and `AcceptShare`, which changes the row that lock returned. A share of another organization is "not found", never "forbidden", so an ID leaks nothing. A test walks the query files and fails when a query has no organization.
- **E-mail** goes out for an offer only. Accounts have no address of their own yet, so accept, level change and end show in the audit entries. The language of the mail is the locale of the offering account.

## Amendment to 0001

`shares` changes:

- `connection_id` is nullable and has no foreign key until `connections` exists.
- `to_organization_id` is null until the offer is accepted.
- New columns: `level`, `to_email`, `token_hash`, `expires_at`, `accepted_at`, `ended_at`, `ended_by_account_id`.

`audit_events` is created as 0001 fixes it. The column `other_organization_id` has no foreign key, so the history of one side survives the deletion of the other, for 90 days, see [0008](0008-account-deletion.md).

## Row-level security

The follow-up task of 0001 gives `shares` this policy: `from_organization_id = current_setting('app.organization_id')::uuid OR to_organization_id = current_setting('app.organization_id')::uuid`. `audit_events` gets the policy of 0001 on `organization_id`. The two queries of the accept path, `LockShareByTokenHash` and `AcceptShare`, work without an organization, so the API role needs a narrow function for them then.

## Consequences

- The endpoints and screens follow with the sign-in, because no request has an acting account yet.
- The sync wiring task binds a share to calendars and removes copies on end.
- A person can send offers to addresses without an account. They expire unused, and the limits bound the mail volume.

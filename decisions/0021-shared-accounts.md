---
status: accepted
date: 2026-12-29
---

# 0021 Shared accounts

## Context

Calbridge needs profile pictures, mailbox confirmation, recovery, second factors and a consistent sign-in across products. Its account UUID already owns memberships, calendar data and an audit history.

## Options

Maintaining separate credential stores would require coordinating revocation and last-method checks across both. Replacing the application account would require changing the ownership and deletion rules for calendars and shares.

## Decision

Use accounts-go and the shared UI for invitations, sign-in, credentials, sessions and profiles. Run the library migrations in `accounts_go`. Keep the same UUID in `public.accounts` for language, state and memberships. The invitation transaction creates the personal organization and its owner. This changes credential ownership in [0001](0001-data-model.md) and [0003](0003-accounts-identities-organizations.md). [0005](0005-sharing.md) continues to expose organization names only.

Keep explicit linking from [0006](0006-identity-linking-and-microsoft-sign-in.md) and exact issuers from [0016](0016-oidc-issuer.md). The first verified Microsoft login binds an imported subject to its tenant under the original client ID. An address alone never identifies an account. Retain the user handle, verification requirement and counter audit of [0011](0011-passkeys.md). The shared service now owns ceremonies. The app origin serves the account handler and application API for the host-only session and CSRF cookies, changing the routing in [0013](0013-web-app.md).

The shared deletion request revokes access immediately. Application cleanup follows [0010](0010-account-deletion-in-two-phases.md) from the original request time. Complete shared erasure after the application account is gone.

## Consequences

Prepare storage while old servers run. Pause writers for a backup and one locked import. Preserve redeemed invitation history and reissue open links. End all previous sessions and unfinished attempts. Before accepting writes, rollback requires restoring the backup and invalidating old sessions. After accepting writes, recover forward. Keep profiles private and include them in owner export version 4.

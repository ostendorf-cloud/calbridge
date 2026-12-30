---
status: accepted
date: 2026-12-30
---

# 0022 Confirm account deletion

## Context

A person can delete their own account. A request can still be withdrawn while the email link is valid. Two people can connect the same Google account.

## Options

Starting cleanup on request would end connections before confirmation. Revoking every Google grant could also interrupt another person's calendar access.

## Decision

Use the deletion service of [0021](0021-shared-accounts.md). Require fresh proof and, when mail and a verified address are available, confirmation by email. Start the seven days of [0010](0010-account-deletion-in-two-phases.md) at confirmation, or at acceptance for immediate deletion. The operator skips confirmation and uses the same cleanup. Personal organizations need no last-owner check. Add one before supporting shared organizations.

Skip Google revocation while another organization outside deletion has a working grant for the same Google account. Always erase the local credential. People remove access at Microsoft and iCloud themselves.

## Consequences

Opening the link leaves access intact. Confirmation ends access immediately. Cleanup includes shares under [0017](0017-shared-calendar-sources.md) and respects an earlier choice to keep copies.

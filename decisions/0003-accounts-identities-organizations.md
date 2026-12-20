---
status: accepted
date: 2026-12-20
---

# 0003 Accounts, identities and organizations

## Context

People sign in with Google, Microsoft, Apple or a passkey. One person has to end up in one account, not one account for each provider. Connecting a calendar is a different act from signing in.

## Options

- The account is the provider user. A second provider makes a second account.
- The account is its own record. A sign-in method is an identity linked to it.

## Decision

- An account has its own ID. An identity (`google`, `microsoft`, `apple`, `passkey`) is linked to it. One account has any number of identities.
- Identities are linked only while signed in, on a settings page.
- A sign-in whose verified e-mail matches an existing account is never merged silently. The person signs in the known way first and then links the new one.
- A calendar grant is not a sign-in. A Google calendar can belong to an account that signs in with Microsoft.
- Every account gets one personal organization with the account as its owner (decision 0001).
- Registration is by invitation. An invitation is bound to one e-mail address and lives 14 days by default, at most 90. The operator creates it with `calbridge-server invite`. Whether registration is open is decided in one place, the function that resolves a sign-in, so opening it changes that function only.
- A redemption checks the invitation, creates the account, its personal organization and the owner membership, and marks the invitation used, all in one transaction under a row lock. A revoked and an unknown invitation give the same answer.

## Consequences

- The invitation model exists before the sign-in. The sign-in task calls `invitation.Service.Redeem` with the verified e-mail of the identity.
- There is no admin role in the API. The operator works with the command.

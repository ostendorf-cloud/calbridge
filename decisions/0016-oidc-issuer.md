---
status: accepted
date: 2026-12-28
---

# 0016 OpenID Connect identities

## Context

An operator can replace the OpenID Connect issuer. Two issuers can assign the same subject to different people.

## Options

A key with only the provider and subject would let a replacement issuer select an existing account. A separate issuer column preserves both values exactly.

## Decision

Amend the identity key of [0001](0001-data-model.md) and [0003](0003-accounts-identities-organizations.md) to (provider, issuer, subject). For `oidc` use the exact verified issuer. Every other provider uses the empty string. Keep issuer and subject internal. The linking rules of [0006](0006-identity-linking-and-microsoft-sign-in.md) apply.

## Consequences

Changing the issuer can leave people without a usable sign-in. They must link another method before the change. A downgrade stops while OpenID Connect identities or attempts remain.

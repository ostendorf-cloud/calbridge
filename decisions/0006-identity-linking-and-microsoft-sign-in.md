---
status: accepted
date: 2026-12-21
---

# 0006 Identity linking and the sign-in with Microsoft

## Context

Decision 0003 says identities are linked only while signed in and never merged by e-mail. It does not say how the API links, where the audit entries of identity changes go, how a Microsoft account proves its address, or how the last identity is protected.

## Options

- Linking through a new redirect address per provider, or through the callback the sign-in already uses.
- Audit entries of identity changes in a new table, or in `audit_events`.
- Trust the e-mail of any Microsoft token, or only a claim that says Microsoft verified it.

## Decision

- **Linking runs through the API.** `GET /v1/auth/{provider}/link` needs a session and starts a sign-in attempt that carries the target account (`signin_attempts.link_account_id`). The provider returns to its existing callback. The callback checks that the session cookie still belongs to that account, links, and does not rotate the session. The link path never compares e-mail addresses. An identity of another account fails with `identity_in_use`, and the answer does not say whose it is.
- **Audit.** `identity.added` and `identity.removed` go into `audit_events` of the personal organization of the account, with subject type `identity`. Registration through an invitation writes `identity.added` too.
- **Microsoft sign-in** is its own package and its own app registration, with separate settings (`CALBRIDGE_SIGNIN_MICROSOFT_*`). The configuration refuses the client ID of the calendar connector. It uses the `common` tenant, scopes `openid email`, the `sub` claim as subject, and checks the issuer by hand against the `tid` claim. The e-mail counts as verified only when the ID token carries `xms_edov` as true. Without it the sign-in fails. A new app registration gives new subjects.
- **The last identity** of an account cannot be removed. The removal locks the account row (`SELECT … FOR UPDATE`) before it counts, so two parallel removals cannot leave none.
- `ResolveSignIn` and `LinkIdentity` are the only writers of identities.

## Amendment to 0003

Linking is no longer only "on a settings page": the API offers the route, and a web app calls it. Everything else in 0003 stands.

## Consequences

- A person whose Microsoft token has no `xms_edov` cannot sign in with it.
- Removing an identity does not end sessions.
- Passkeys and Sign in with Apple add their own kinds later and reuse the link and last-identity rules.

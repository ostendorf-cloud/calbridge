---
status: accepted
date: 2026-12-21
---

# 0011 Passkeys

## Context

Decision 0003 lists the passkey as a kind of sign-in, and decision 0006 says passkeys come later and reuse the link and last-identity rules. A person adds passkeys while signed in and later signs in with one, without a password and without a provider.

## Options

- A WebAuthn library, or the protocol written by hand. Parsing attestation objects, COSE keys and signatures by hand is the part that goes wrong, so a maintained library is the safer choice.
- One identity for all passkeys of an account, or one identity for each passkey. A row for each passkey lets the list, the removal and the last-identity rule work as they do for providers.
- Challenges in `signin_attempts`, or in a table of their own. The provider check and the columns of `signin_attempts` (state, nonce, verifier) do not fit a ceremony.

## Decision

- **Library.** `github.com/go-webauthn/webauthn`, pinned in `go.mod` at a release that is at least two weeks old. Attestation is `none`. The AAGUID is stored and never checked.
- **Storage.** Each passkey is a row in `identities` with provider `passkey` and the credential ID in base64url without padding as subject. The row `passkey_credentials` next to it holds the public key, the sign counter, the transports, the AAGUID and the backup flags. Removing the identity deletes the credential by `ON DELETE CASCADE`. `identities.email` is not null, so a passkey stores an empty string, and the contract says the field is empty for passkeys.
- **User handle.** The WebAuthn user ID is the 16 bytes of the account UUID. It is opaque and holds no personal data.
- **Discoverable login.** The login options have no `allowCredentials`. Registration and login require user verification, and registration requires a resident key.
- **A login never registers.** A passkey has no verified e-mail address, so a passkey sign-in never creates an account, never redeems an invitation and never calls `ResolveSignIn`. An unknown credential, a user handle that is not the account of the credential, a bad signature, a missing, used or expired challenge and a disabled account all give the same `signin_failed`.
- **Counter.** When the stored sign count is above 0 and the new count is not greater, the login is refused, the audit entry `identity.passkey_counter_rejected` is written into the personal organization and the credential is kept. A stored 0 with a new 0 is accepted, which is how synced passkeys behave.
- **Challenges.** The table `passkey_ceremonies` holds the library's session data. A row is bound to the browser by the hash of a cookie, like `connect_attempts`, lives 5 minutes and is deleted on first use. A registration row carries the account, and the end of the registration checks that the session is still that account. The new tables have no row-level security, like the other account-scoped tables.
- **Relying party.** The RP ID is the host name of `CALBRIDGE_APP_URL` without the port. The allowed origins are `CALBRIDGE_ALLOWED_ORIGINS`. There are no new settings.
- **Writers of identities.** `AddPasskey` is the third writer of identities next to `ResolveSignIn` and `LinkIdentity`. It amends decision 0006, which names two.
- **Two passkeys.** Having at least two passkeys on different devices is advice in the contract, the app and the documentation. Nothing enforces it.

## Consequences

- A person whose only identity is a passkey cannot remove it (decision 0006).
- A passkey is bound to the host name. A change of `CALBRIDGE_APP_URL` to another host makes every stored passkey unusable.
- A passkey that the platform syncs reports a counter of 0, and the counter rule lets it in. A cloned authenticator that reports 0 is not detected.
- The client sends no names for passkeys, so the list shows the date added and the last use.

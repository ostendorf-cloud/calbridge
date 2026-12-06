# internal/auth

`internal/auth` holds login.

- Local accounts: a password hashed with Argon2id and a TOTP second factor.
- Sign in with any provider `internal/config` loads from `OIDC_*`, through govue's `oidc.Set`.
- calbridge owns identity and depends on no external identity provider.
- Both paths produce one `Identity`, so nothing above branches on login method.

## Sign-in providers

- `NewProviders` wraps `oidc.NewSet`. No configuration is an empty set, not an error.
- A verified identity names its provider by issuer. `Providers` maps the canonical issuer back to
  the provider name, so two providers on one issuer are refused.
- `NewProviders` checks the scopes it is handed. Apple asks for `openid` alone. Every other
  provider asks for `openid` and nothing beyond `profile` and `email`.
- `SignIn` looks the identity up first. A known identity signs in, a disabled account refused.
- A new identity on a closed instance is refused before any write.
- microsoft and apple then get a placeholder address through `RegisterWithIdentity`. A
  placeholder never counts as verified.
- Every other provider goes through govue's `page.OIDCRegistrar`. It creates an account only for
  a verified email. A claim inside `PlaceholderEmailDomain` is refused.
- `oidcAccounts` is the registrar's adapter. `OIDCLinks` is `page.OIDCLinks` and
  `page.OIDCIdentities` for the account page.
  - A disabled account cannot link and answers `page.ErrNotFound` to the registrar.
  - `Unlink` uses `UnlinkUnlessLast`. An account without a password keeps its last identity.
- `NewAccountStore` is the read side of govue's `account.Store` for the account page. It finds
  an active account by address and hands over its hash. Every write refuses.
- One callback serves sign-in and link. The sign-in side refuses a login with `oidc.Login.Link`
  set, and the refusal reaches `OnError` like `ErrRegistrationClosed`. govue's link side refuses
  the other kind.

## Provider identity versus calendar account

- A provider identity used to sign in is never matched against a provider account another user
  connected as a calendar. That collision creates a separate account.
- The rule is structural. The `Store` interface this package defines exposes no connection
  repository, so no code here can reach one.

## Closing registration

- Registration is open by default. `WithRegistrationClosed` closes it.
- One option closes both ways in. `SignUp` refuses, and a provider sign-in refuses when it would
  create an account.
- Both return `ErrRegistrationClosed` before any write. An existing account still signs in.
- govue's `oidc` handlers hide the cause of a `StartSession` error. The refusal reaches `OnError`
  through a per-request holder, so the browser gets a 403 and not a generic provider error.

## Argon2id concurrency

- How many Argon2id derivations may run at once is capped here, against the chart's own memory
  limit.
- `internal/depsync` fails if the two stop agreeing.
- `HoldHashSlot` holds one slot for a whole request whose derivation runs in govue's hasher. The
  cap then stays process-wide. Nothing under the hold may call `derive`, or it deadlocks.

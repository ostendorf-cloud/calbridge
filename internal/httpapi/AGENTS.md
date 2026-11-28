# internal/httpapi

`internal/httpapi` builds the HTTP handler.

- The admin listener serves liveness, readiness and metrics.
- The public listener serves signup, login, logout, `GET` and `DELETE /api/v1/me`, the sign-in
  provider list and a pair of routes per configured provider.
- It also serves the SPA fallback for the embedded Vue build.
- Every account decision belongs to `internal/auth`. This package decodes a request, calls that
  package and turns the answer into JSON or a session cookie.
- `graph.go` carries the sync graph API the canvas is a view of: `GET /api/v1/graph`, the edge
  routes and the grant routes.
- `webhook.go` carries the Google push endpoint, `POST /api/v1/hooks/google`. It is mounted only
  when `Deps.GooglePush` is set, and only with a rate limit budget in `Deps.GoogleWebhookLimits`.
- `connections.go` carries the connection API: `POST /api/v1/connections/google/start`,
  `GET .../google/callback` and `DELETE /api/v1/connections/{id}`. They are mounted only when
  `Deps.Connections` is set.
  - The flow state lives in the signed login cookie, next to the user id and the PKCE verifier.
    The callback reads it once, compares the state in constant time, refuses a flow with no
    verifier and refuses a session of another user.
  - Every callback outcome is a 303 to `/?connection=<word>`. No provider text reaches the address.
  - A delete answers 409 while an edge or a share names a calendar of the connection.
- `webhook_microsoft.go` carries the Microsoft Graph endpoint, `POST /api/v1/hooks/microsoft`. It
  is mounted only when `Deps.MicrosoftPush` is set, and only with a budget in
  `Deps.MicrosoftWebhookLimits`.
  - It sits outside the CSRF protector and the session. Each subscription's `clientState`,
    checked in `microsoft.Watcher.Notify`, is its authentication.
  - A request with `validationToken` is the creation handshake. The token is echoed as
    `text/plain` with 200, and no other input is echoed.
  - A batch is answered 202. It is 403 only when every accepted notification had a wrong
    `clientState`. An unknown subscription is answered like a known one.
  - A declared body above 256 KiB is 413 and malformed JSON is 400. Over a budget is 429 with
    `Retry-After`. At most 100 notifications of a batch are read.
  - The limiter is the Google one: the channel bucket is keyed by subscription id.

## The Google webhook

- It sits outside the CSRF protector and the session. The channel's own random token, checked in
  `google.Watcher.Notify`, is its authentication.
- A wrong token is 403. An unknown channel, an accepted notification and a replay are 204, so the
  answer says nothing about which channel ids exist.
- Over a rate limit is 429 with `Retry-After`. A declared body above 1 KiB is 413.
- The body is never read and nothing from the request is logged or echoed.
- The route has its own limiter, built in `NewHandler` from `Deps.GoogleWebhookLimits`. A
  `GooglePush` with an unusable budget makes `NewHandler` return `ErrWebhookBudget`. The handler
  takes the limiter as an argument, so no code path mounts the route without one.

## Rules in graph.go

The file's own doc comment writes them out.

- Every handler reaches the store only through `inUserScope`. Row level security, not a
  conditional, bounds a read.
- A refusal for a row that does not exist and one for a row the caller may not see are the
  identical answer.
- `internal/sync` stays the only package that decides what a detail level means, through
  `MaskFor`, `CheckGrants` and `CheckLoop`.

## The mirror

- `Deps.Mirror` is required. `NewHandler` refuses a nil one.
- A handler never calls a provider inside `Store.WithUser`. An edge into a calendar calbridge
  creates takes two scopes with `Mirror.CreateCalendar` between them.
- The calendar row is written once, with the provider's own id. The application role has no
  `UPDATE` on `calendars`.
- A failed second scope discards the provider calendar again.
- The second scope runs under `Mirror.Lock`, the lock the teardown holds. A wait of more than
  `providerCallTimeout` answers `503 busy` and discards the provider calendar. The lock is
  released before any provider call.
- Deleting an edge runs the teardown before the row goes. Revoking a grant queues the teardown of
  the edges it covered.
- A handler never logs or returns a raw mirror error. The framework logs what a handler returns, so
  the error names the step and `provider.Reason` and drops the provider's text.
- A refused credential answers `502 credential_refused` and shows as `credential_refused` on the
  edge in `GET /api/v1/graph`.

## Public site link

- `newSPAHandler` substitutes `config.publicSiteUrl` into the served `index.html` in place of a
  placeholder.
- It refuses a build whose `index.html` carries no placeholder. See
  `cmd/calbridge-landing/AGENTS.md` for the landing side of the same mechanism.
- The value is escaped for the attribute it lands in.
- `PUBLIC_SITE_URL` and `APP_URL` are checked to the same strictness, credentials in the URL
  included.

## Closed registration

- `Deps.RegistrationClosed` closes both ways in, `POST /api/v1/auth/signup` and a first sign-in
  through a provider.
- A refusal is a 403 with the code `permission_denied`.
- Both paths build it through `registrationClosedError`.
- `GET /api/v1/auth/providers` carries `registration_open`, so the login screen can say so.
- An existing account still signs in.

## Rate limits

- There are three budgets, not one.
- The routes a request reaches with no session carry one.
- `POST /api/v1/grants` carries its own, so an ordinary share cannot spend what a login needs.
- The Google webhook carries its own, because neither of the other two fits. Both are sized for
  people, not for Google's senders, and sharing the login budget would let a flood of
  notifications spend what a login needs.
  - It is two token buckets: one per `X-Goog-Channel-ID` and one for the whole route.
  - The channel bucket is taken first, so a flooded channel stops at its own bucket and spends
    nothing global.
  - An empty id or one above 128 bytes shares one bucket. That keeps the key set bounded.
  - The variables are `GOOGLE_WEBHOOK_RATE_LIMIT_*` and `GOOGLE_WEBHOOK_GLOBAL_RATE_LIMIT_*`.
    See `internal/config/AGENTS.md`.

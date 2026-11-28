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
- `graph_service.go` is the exported `Graph`, the same rule bodies without a web session. It is
  what `cmd/calbridge-mcp` calls, so the two entrances cannot give two answers.
  - Each change takes an `Audit` hook that runs inside the change's transaction. Its error
    rolls the change back.
  - `Refusal` turns an error into the status, code and message a caller may show. A server
    fault collapses to a generic 500. Only the `busy` answer keeps its code.
- `tokens.go` carries the API token routes: `GET` and `POST /api/v1/tokens` and
  `DELETE /api/v1/tokens/{id}`.
  - A mint answers the secret once with `Cache-Control: no-store`. A list never shows one.
  - A token of another account is refused as a token that does not exist.
  - A user holds at most 25 live tokens. A lifetime is 1 to 365 days.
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
- `webhook_microsoft.go` carries `POST /api/v1/hooks/microsoft`, mounted only with
  `Deps.MicrosoftPush` and `Deps.MicrosoftWebhookLimits`. See `docs/microsoft-connector.md`.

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

- There are four budgets, not one.
  - The routes a request reaches with no session carry one.
  - `POST /api/v1/grants` carries its own, so a share cannot spend what a login needs.
  - The Google webhook and the Microsoft webhook carry one each. A flood of notifications must
    not spend what a login needs.
- A webhook budget is two token buckets: one for the whole route and one per sender id.
  - Google takes the channel bucket first, keyed by `X-Goog-Channel-ID`. A flooded channel stops
    at its own bucket and spends nothing global.
  - Microsoft takes the route bucket first, before the body is read. Then each notification takes
    its subscription's bucket, and one over it is dropped.
  - An empty id or one above 128 bytes shares one bucket. That keeps the key set bounded.
  - Google reads `GOOGLE_WEBHOOK_RATE_LIMIT_*` and `GOOGLE_WEBHOOK_GLOBAL_RATE_LIMIT_*`, see
    `internal/config/AGENTS.md`. Microsoft has no variables yet, the caller sets the `Deps` field.

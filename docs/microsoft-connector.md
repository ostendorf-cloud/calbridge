# The Microsoft connector

`internal/provider/microsoft` is the Microsoft 365 calendar connector on Microsoft Graph v1.0.
`docs/adr/0003-microsoft-connector-reads-by-delta-window-and-renews-in-place.md` records the
decisions behind it. `docs/deliberate-gaps.md` lists what it does not do yet.

## Connector

- It implements `provider.Connector`, `ContentNormaliser` and `CredentialDecoder`.
- `cmd/calbridge` wires it when `MICROSOFT_CALENDAR_CLIENT_ID` is set. See "Wiring" below.
- `Changes` reads `calendarView/delta` over a window of 30 days back and 365 days ahead.
- A stored position whose window has half a year or less left is `ErrSyncTokenInvalid`.
- The capabilities declare push notifications, calendar creation and content normalisation.
- They declare no native recurrence, no instance writes, no attendees and no floating times.
- A series, an instance, a cancelled event and a floating time are refused with `ErrUnsupported`
  on a write.
- A read lists no series. `calendarView` returns occurrences and exceptions as events of their own,
  with `type` `occurrence` or `exception`, and the connector has no instance model.
  - An incremental run reports each such event, and a series master, as a deletion. That removes
    a copy of an event that became a series, and is harmless for an id never mirrored.
  - An initial sync skips them. A calendar mirrors its single events only.
- A delta page carries no extended properties, and `calendarView/delta` takes no `$expand`.
  - `Changes` reads the marker of each upserted event with one `GET` of that event and
    `$expand=singleValueExtendedProperties(...)`.
  - A page of 100 events costs up to 100 reads. `$batch` would cut that, and is not used yet.
  - An event that is gone by the read is skipped. The next delta run reports it as removed.
  - The shape of this read comes from the Graph documentation. No tenant has run it.
- `CreateEvent` and `UpdateEvent` answer the event with the marker of the input, because a write
  carries no extended properties.
- `UpdateEvent` sends `If-Match` with the event's ETag.
- A Windows zone name is translated to IANA in `zones.go`.
  - An unknown zone in the response itself fails the page.
  - An unknown `originalStartTimeZone` on a timed event reads as the same instant in UTC. The
    instant stays exact and only the zone's name is lost.
  - That deviates from the issue comment, which asks for a refusal. The owner decides whether a
    refusal replaces the fallback.
  - An all-day event with an unknown zone and a time other than UTC midnight is refused.
  - An all-day event at UTC midnight is that date as it stands. Any other time moves into the zone
    the event was created in. Graph's own shape for an all-day event is not verified.

## Wiring

- `MICROSOFT_CALENDAR_CLIENT_ID`, `MICROSOFT_CALENDAR_CLIENT_SECRET` and the optional
  `MICROSOFT_CALENDAR_TENANT` configure the app registration. Without a client id there is no
  connector and no route.
- The redirect URL is `AUTH_BASE_URL` plus `/api/v1/connections/microsoft/callback`. It has no
  variable of its own, as for Google.
- `POST /api/v1/connections/microsoft/start` and `GET /api/v1/connections/microsoft/callback` run
  the code flow with PKCE. The flow cookie names the provider, and a callback for another provider
  is refused before any code is exchanged.
- The stored credential is the refresh token alone. The platform replaces it on every refresh.
  `cmd/calbridge` hands each new one to the connector's rotation hook, which writes it through
  `UpdateCredentials` in the owner's scope. That is the same path that encrypts the first one.
- A failed write fails the refresh. The connector then keeps the old token, which the platform
  honours for a while.
- Disconnect deletes the rows and tears down the subscriptions. The grant stays at Microsoft, and
  the mirror service logs that.
- One pusher picks the watcher by the credential's provider. A provider without push is a no-op,
  and the scheduled pass covers it.
- Subscriptions open on each pass, renew 1 hour before expiry and stop with the edge.
- `WEBHOOK_BASE_URL` is shared with Google. The Microsoft route needs it and the client id.
- `MICROSOFT_WEBHOOK_RATE_LIMIT_BURST`, `_PER` and the `GLOBAL` pair set the route budgets.

## Subscriptions

- `Watcher` keeps one subscription per calendar, each with its own random `clientState`.
- `Notify` compares the `clientState` in constant time.
- `Notify` returns `ErrUnknownSubscription` or `ErrBadClientState`.
- A subscription lives 48 hours and is extended with a PATCH. One Graph lost is created again.
- The notification address must be `https`.
- Subscriptions live in memory only.

## The webhook route

- `internal/httpapi/webhook_microsoft.go` serves `POST /api/v1/hooks/microsoft`.
- It is mounted only when `Deps.MicrosoftPush` is set, and only with a budget in
  `Deps.MicrosoftWebhookLimits`.
- It sits outside the CSRF protector and the session. Each subscription's `clientState`, checked in
  `microsoft.Watcher.Notify`, is its authentication.
- A request with `validationToken` is the creation handshake. The token is echoed as `text/plain`
  with 200, and no other input is echoed.
- A batch is answered 202. It is 403 only when every accepted notification had a wrong
  `clientState`. An unknown subscription is answered like a known one.
- A declared body above 256 KiB is 413 and malformed JSON is 400.
- Over a budget is 429 with `Retry-After`. At most 100 notifications of a batch are read.
- The limiter is the Google one. The channel bucket is keyed by subscription id.
- Nothing from the request is logged or echoed, apart from the validation token.

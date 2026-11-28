# internal/provider

`internal/provider` defines the one connector interface every provider implements.

- List calendars and read changes since a token.
- Create and delete a calendar it owns.
- Create, update and delete an event it owns.

## Registry and capabilities

- A connector registers itself into a registry under a provider id.
- It declares its capabilities: push notifications, native recurrence rules, calendar creation,
  attendees, floating times.
- Adding Google Calendar, Microsoft Graph or a CalDAV profile is a new package and one line of
  wiring. It is never an edit to a switch statement in the engine.
- A connector also declares whether it writes one overridden occurrence and whether it rewrites
  content on write. It answers what a write turns an event into where it does.

## One normalised model

- Connectors speak one normalised event type and never leak a provider's own model.
- Everything provider-shaped stays inside its package.

## Event id space

- A connector owns the event id space.
- A provider's own identifier becomes an `Event.ID` through `EventIDOf`. It escapes the
  separator a derived occurrence id is joined with.
- `NativeIDOf` is the one way back.
- So a plain event id can never read as an occurrence of another event, whatever a server names
  a resource.
- A caller that has the event reads `Recurrence.MasterID`. One that has only an id cuts it with
  `CutInstanceID`.

## caldav

- `internal/provider/caldav` is the generic CalDAV connector, driven by one profile per server.
- iCloud is the first profile. The package is the only connector so far.

## google

- `internal/provider/google` is the Google Calendar connector, on the standard library alone.
- The refresh token is the stored credential. `EncodeCredential` and `DecodeCredential` carry it,
  and the credential prints redacted. The caller encrypts the bytes at rest.
- `AuthURL`, `Exchange` and `Revoke` are the OAuth connection flow. They are not on the
  `Connector` interface. `AuthURL` and `Exchange` use PKCE with `NewVerifier`, and both refuse an
  empty verifier.
- `cmd/calbridge/google.go` builds the one shared `*google.Connector`, nil without
  `GOOGLE_CALENDAR_CLIENT_ID`, and adapts it to `mirror.OAuth`. `internal/mirror` imports no
  provider package.
- `Exchange` needs a connection name before the row exists. The adapter passes a random
  placeholder. The stored credential carries the refresh token only.
- A write sends `sendUpdates=none` and no attendee list. The capability `Attendees` is false,
  because Google may still mail a guest with `sendUpdates=none`.
- A cancelled occurrence of a series is never a deletion. `Changes` records it as an `EXDATE`
  line on the master and reports the master again, in an initial sync as in an incremental one.
- It deletes a calendar only after reading that the account owns it and that calbridge's
  description is on it.
- `Watcher` keeps the `events.watch` channels: it opens, renews and stops them and verifies each
  notification. Its state is in memory only.
  - Every channel has its own random token, compared in constant time.
  - A message number that is not newer than the last accepted one is a replay.
  - The `sync` message calls no sink.
  - A renewal opens the new channel before it stops the old one.
  - The address must be HTTPS.
  - `cmd/calbridge/googlepush.go` builds the one Watcher, only with a connector and
    `WEBHOOK_BASE_URL`. The route and `mirror.Options.Pusher` get that same instance, and both
    stay nil without it. The Watcher renews its channels in a loop beside the mirror.
  - A lost notification costs a delay, because the reconcile loop reads the calendar anyway.
- Tests replay hand written bodies from `testdata/` through a fake `Doer`. No live account is used.

## microsoft

- `internal/provider/microsoft` is the Microsoft 365 connector on Microsoft Graph, on the standard
  library alone. It implements `provider.Connector`, `ContentNormaliser` and `CredentialDecoder`.
  It is not wired into `main.go` yet. See `docs/deliberate-gaps.md` and
  `docs/adr/0003-microsoft-connector-reads-by-delta-window-and-renews-in-place.md`.
- `Changes` reads `calendarView/delta` over a window of 30 days back and 365 days ahead. A stored
  position whose window has half a year or less left is `ErrSyncTokenInvalid`.
- The capabilities declare push notifications, calendar creation and content normalisation. They
  declare no native recurrence, no instance writes, no attendees and no floating times. A series,
  an instance, a cancelled event and a floating time are refused with `ErrUnsupported`.
- `CreateEvent` and `UpdateEvent` answer the event with the marker of the input, because a write
  carries no extended properties. `UpdateEvent` sends `If-Match` with the event's ETag.
- A Windows zone name is translated to IANA in `zones.go`. A zone the table lacks fails the page.
- `Watcher` keeps one subscription per calendar, each with its own random `clientState`.
  - `Notify` compares the `clientState` in constant time and returns `ErrUnknownSubscription` or
    `ErrBadClientState`.
  - A subscription lives 48 hours and is extended with a PATCH. One Graph lost is created again.
  - The notification address must be `https`.
  - Subscriptions live in memory only.
- `AuthURL`, `Exchange` and `Revoke` are the OAuth flow. `AuthURL` and `Exchange` use PKCE with
  `NewVerifier`. The tenant defaults to `organizations` and is checked before it enters a path.
- The identity platform rotates the refresh token on every refresh. `WithRotation` names the hook
  that receives each new credential. The hook runs before the new access token is used, and a
  failing hook caches nothing.
- `Revoke` returns `ErrGrantRemains`, because no endpoint revokes one refresh token.
- A 429, or a 503 or 504 with `Retry-After`, is a `*RateLimitError` that carries the delay. The
  connector never sleeps or retries it.
- A link in a response, such as `@odata.nextLink`, is followed only when it names `https` and
  `graph.microsoft.com` under `/v1.0`, and its path is clean: no dot segment, no double slash.
- The credential, the OAuth config and the connector print redacted through `%v`, `%+v`, `%#v` and
  `slog`.
- A transport error carries its cause and never the request URL.
- The connector marks a calendar it created with the name suffix `(calbridge)`, set off by one
  space. It deletes only a calendar that is editable, not the default and carries the suffix.
- Tests replay hand written bodies from `testdata/` through a fake `Doer`. No live account is used.

## providertest

- `internal/providertest` holds the in-memory connector every consumer of `internal/provider`
  tests against.
- It is not a test file. `internal/provider`'s own tests and `internal/sync`'s both import it.
- A fake written once per consumer is one contract read twice, and the readings drift.

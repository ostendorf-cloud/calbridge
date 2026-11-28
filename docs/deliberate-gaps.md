# Deliberate gaps

What the code does not do yet, on purpose.

## No route creates a provider connection

- The connector registry and the sync engine are wired into the running service.
- No route creates a provider connection yet, so no calendar credentials are stored.
- The engine therefore has nothing to run on, and no event is written into a provider calendar.
- The landing server's privacy policy says this in its own "What is not in operation yet"
  section, rather than describing the design as if it ran.
- Keep the two together when a connection route lands.

## A refused credential is remembered in memory

- The mirror service records which edges the provider turned away, and the graph API shows it as
  `credential_refused`.
- The record is lost on restart and is rebuilt by the next pass.
- Deleting an edge answers `credential_refused` while its credential is refused, and the edge
  stays. No route exists yet to reconnect an account, so that edge cannot be removed meanwhile.
- An edge whose stored credential cannot be decoded, or whose provider is not registered, cannot
  be deleted either, because the binder cannot build its endpoint and the delete stops before
  the engine runs.

## The Google connector is not wired

- `internal/provider/google` implements the connector, but no `main.go` line registers it.
  Issue 122 covers the registry wiring and the connection route. Issue 120 wires the push
  webhook only.
- `google.Watcher` opens, renews and stops the push channels. Nothing constructs one yet, so no
  channel exists and `Deps.GooglePush` stays nil. The route at `httpapi.GoogleWebhookPath` is
  mounted only when it is set. Changes are read by the reconcile loop alone until issue 120
  builds the push dependency.
- A real Google account needs the OAuth verification. Issues 44 and 53 track it.
- Channel state is held in memory. After a restart a notification names an unknown channel and
  is refused, and the reconcile loop covers the gap until a channel is opened again.
- The `Watcher` does not rebuild its channels after a restart. Where it learns
  which calendars to watch is part of issue 122.

## The Google webhook has no rate limiter

- `POST /api/v1/hooks/google` is reachable without a session and carries no rate limiter.
  Every other such route does.
- Neither existing budget fits. Both are sized for people, not for Google's senders.
- Sharing the login budget would let a flood of notifications spend what a login needs.
- A third limiter needs its own configuration and chart values. Issue 120 sizes it when it wires
  the route. The route is mounted only when `Deps.GooglePush` is set, and nothing sets it yet.
- Until then the route reads no body and touches no store. It does one map lookup and one
  constant time compare.
- `internal/httpapi/AGENTS.md` records the same exception under "Rate limits".

## Google cannot write an occurrence

- A cancelled occurrence of a recurring event is read as an `EXDATE` line on its master, in an
  initial sync and in an incremental one. The connector reports no deletion for it.
- The read costs one extra `events.list` call per series a page names, asked for by its
  `iCalUID`. It is paid on every reconcile pass, and one refused call fails that pass. That a
  response to it lists the cancelled occurrences is the documented shape and was not checked
  against a live account.
- Google writes its own exclusions as `EXDATE;TZID=...`. The sync engine's `parseRule` reads
  that form and applies the zone to the excluded dates. A zone it cannot load, and a `TZID` on a
  date, a UTC value or a series without a zone, is refused with `ErrUnsupportedRecurrence`.
  The lines this connector writes still carry no parameter.
- The connector declares no instance writes, so it refuses such a write with `ErrUnsupported`.
- An occurrence moved or edited at Google is read as an override that names its master.
- No Google response was captured from a live account. The recorded bodies under
  `internal/provider/google/testdata` are written to the documented shapes.

## The Microsoft connector is partial and not wired

- `internal/provider/microsoft` holds the OAuth flow, the credential, the access token cache, the
  request client and the calendar methods. It does not implement `provider.Connector` yet. Reading
  and writing events, the capabilities and the change notification subscriptions are issue 11's
  later slices.
- No `main.go` line registers it. The registry wiring, the connection route, the webhook route
  and the calendar discovery are separate follow-up issues, as for Google.
- A real Microsoft tenant needs an Entra app registration with the delegated `Calendars.ReadWrite`
  permission. A work or school tenant may require an administrator's consent.

## Microsoft rotates the refresh token on every refresh

- The identity platform answers a refresh with a new refresh token. The connector hands the new
  credential to the `WithRotation` hook before it uses the new access token, and fails the call
  where the hook fails.
- Nothing supplies a hook yet, because no code stores a connection. The wiring issue must store
  the new bytes through the same path that encrypts the first ones.
- Until a hook exists, a rotated token lives in process memory only. After a restart the stored
  token may be dead, and the connection asks for a new consent.

## A Microsoft grant cannot be revoked by the connector

- The identity platform has no endpoint that revokes one refresh token.
- `Revoke` drops the cached tokens and returns `ErrGrantRemains`. The grant stands at Microsoft
  until the user removes the application's access in their account, or an administrator withdraws
  the consent.
- The disconnect route must treat `ErrGrantRemains` as done and say where the user finishes.

## Microsoft responses were not checked against a live tenant

- No response from a live Microsoft account was read to write the connector.
- The recorded bodies under `internal/provider/microsoft/testdata` are written to the shapes the
  Graph and identity platform reference pages document.
- A calendar carries no zone and no description in Graph. The connector marks the calendars it
  creates with a name suffix, and the user sees it.

## The teardown of a shared managed calendar

- `internal/sync`'s teardown removes a managed calendar at the provider only when no edge of any
  user names it. See `internal/sync/AGENTS.md`.
- The check and the delete are one step under one user's lock only. Two teardowns of the last
  edges of two users can both keep the calendar. It then stays at the provider with no edge.
- A grantee's last edge over an owner's managed calendar can remove it at the provider. The row
  and the grant stay until the grant goes.
- A source whose grant was revoked binds to the zero endpoint, so its teardown never removes it.

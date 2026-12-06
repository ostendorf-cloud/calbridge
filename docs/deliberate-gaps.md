# Deliberate gaps

What the code does not do yet, on purpose.

## Only Google has a connection route, and the SPA has no button for it

- The connector registry and the sync engine are wired into the running service.
- `POST /api/v1/connections/google/start` and its callback create a Google connection when
  `GOOGLE_CALENDAR_CLIENT_ID` and `GOOGLE_CALENDAR_CLIENT_SECRET` are set. No other provider has
  a connection route.
- The SPA has no button that calls the route. A person cannot connect an account from the UI yet.
- The landing server's privacy policy still says in its "What is not in operation yet" section
  that no calendar credentials are stored. Keep the two together when the button lands and the
  OAuth verification clears.
- The flow state lives in the signed login cookie the sign-in flows share. Starting a sign-in
  during a connection flow replaces it, and the callback then answers `failed`.
- The callback discovers calendars once. A calendar created at Google later does not appear.
- `DELETE /api/v1/connections/{id}` answers 409 while an edge or a share names one of the
  connection's calendars. The check and a concurrent edge creation can race. The second check
  then refuses after the revocation already ran, so the rows stay with a revoked token and the
  request answers 409. A retry succeeds once the edge is removed.
- `Exchange` runs under a placeholder connection name, because Postgres assigns the id at
  insert. The access token it returned stays cached in memory under that name until it expires.

## A refused credential is remembered in memory

- The mirror service records which edges the provider turned away, and the graph API shows it as
  `credential_refused`.
- The record is lost on restart and is rebuilt by the next pass.
- Deleting an edge answers `credential_refused` while its credential is refused, and the edge
  stays. No route exists yet to reconnect an account, so that edge cannot be removed meanwhile.
- An edge whose stored credential cannot be decoded, or whose provider is not registered, cannot
  be deleted either, because the binder cannot build its endpoint and the delete stops before
  the engine runs.

## Google push is a shortcut, not the floor

- `main.go` registers the Google connector when the client is configured. With `WEBHOOK_BASE_URL`
  set as well, it builds one `google.Watcher` and gives it to `mirror.Options.Pusher` and
  `Deps.GooglePush`. Without either, no channel is opened and the route is not mounted.
- A notification asks for one more full pass and names no calendar. Passes started this way are
  at least `TriggerGap` apart, ten seconds, so a busy calendar costs a pass per gap.
- The scheduled pass stays the floor. A lost notification costs a delay.
- A grantee's edge on an owner's calendar is invisible to the owner. Deleting it never stops the
  channel, and removing the owner's last own edge does not either while a grant names the
  calendar. Revoking the grant stops no channel.
  - The renewal loop replaces every channel the watcher holds, whether or not an edge still
    reads its calendar. Such a channel lives until the next restart or until the owner
    disconnects the connection, which needs the grants and edges on its calendars gone first.
  - Each renewal is one watch call and one stop call at Google with the owner's credential. A
    renewal runs once the channel is within an hour of its expiry. Each notification on the
    channel asks for a full pass.
  - Dropping a channel that no edge read during the last pass would remove the cost. That is
    not built.
- A real Google account needs the OAuth verification. Issues 44 and 53 track it.
- Nothing here ran against a live Google account. The connection flow, the calendar listing,
  the revocation and the channel calls are tested against fakes only.
- Channel state is held in memory. After a restart a notification names an unknown channel and
  is answered with `204`, which starts no pass. The first pass opens the channels again.
  - A channel opened before the restart keeps delivering at Google until Google lets it expire.
    Nothing stops it, because the service no longer holds its id.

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

## The Microsoft connector has not met a tenant

- `internal/provider/microsoft` implements `provider.Connector`, with push notifications through
  `Watcher` and the route `POST /api/v1/hooks/microsoft`. See `docs/adr/0003-*.md`.
- `cmd/calbridge` wires it, the connection routes and the pusher by provider. See
  `docs/microsoft-connector.md`. Every test runs against fakes and recorded bodies.
- The owner checks three things against a real tenant before relying on it:
  - The event marker read. The `$expand` of the extended property on a single event.
  - The all-day shape. How Graph returns the start and end of an all-day event.
  - The subscription lifetime. Whether Graph accepts 48 hours for a calendar event resource.
- Exchange on-premises and application permissions are out of scope.
- The `Watcher` keeps its subscriptions in memory. After a restart it holds none, and each
  notification is refused as unknown until the mirror calls `Watch` for the calendar again.
- The connector handles no recurring event. A read skips the occurrences, exceptions and series
  masters of a series, and an incremental run reports them as deletions. A write of a series, an
  instance, a cancelled event or a floating time is refused with `ErrUnsupported`.
- Lifecycle notifications from Graph, such as `reauthorizationRequired`, are not handled.
- A real Microsoft tenant needs an Entra app registration with the delegated `Calendars.ReadWrite`
  permission. A work or school tenant may require an administrator's consent.

## Microsoft rotates the refresh token on every refresh

- The identity platform answers a refresh with a new refresh token. The connector hands the new
  credential to the `WithRotation` hook before it uses the new access token, and fails the call
  where the hook fails.
- `cmd/calbridge` supplies the hook. It writes the new token through `UpdateCredentials` in the
  owner's scope, the path that encrypts the first one. Encryption at rest is covered by the
  integration tests of the store, which a local run skips.
- The hook knows an owner only for a connection the binder has resolved in this process. A
  rotation for any other connection fails the refresh, and the next pass binds it first.
- The token returned by the code exchange is stored as it is. The first refresh runs under the
  connection's real id and rotates through the hook.

## A Microsoft grant cannot be revoked by the connector

- The identity platform has no endpoint that revokes one refresh token.
- `Revoke` drops the cached tokens and returns `ErrGrantRemains`. The grant stands at Microsoft
  until the user removes the application's access in their account, or an administrator withdraws
  the consent.
- Disconnect treats `ErrGrantRemains` as done. It deletes the connection and logs that the grant
  stays at the provider.
- Nothing tells the user to remove the application's access in their Microsoft account. The web
  has no connection screen yet. That text belongs there.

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

## An account without a password cannot unlink an identity

- govue's account page asks for the current password on every unlink. An account that has none
  cannot unlink any identity, even when it holds two.
- That covers every Microsoft and Apple account, which sign up with a placeholder address and no
  password.
- Removing the last identity is refused for such an account in any case, so the gap only
  blocks the removal of a spare one.
- No second proof route exists yet, for example signing in again at the provider. Issue #173
  tracks it.

## govue's account page contract suite does not run yet

- `account/page/pagetest.Run` always runs the deletion store checks, which calbridge cannot
  satisfy because it has no account deletion queue. The page is tested through
  `internal/httpapi`'s own tests meanwhile.
- The call follows once govue releases an entry point that runs the identity checks alone.
  Issue #172 tracks it.

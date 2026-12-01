# internal/mirror

`internal/mirror` runs the sync engine inside the service. `internal/sync` decides what an edge
copies. This package decides when that happens and what the engine reaches a provider with.

## What it owns

- `Binder` is the `sync.Binder` the engine is built with. It resolves an edge to its two
  endpoints and decrypts the stored credential through the connector's own decoder.
- A shared source is read in the owner's scope, after the edge owner's own scope confirmed the
  grant. The schema withholds that read from the grantee on purpose. Never widen the policy.
- A source the user can no longer reach binds to the zero endpoint, not an error. The engine's
  teardown needs only the target.
- `Service` is the trigger, the per-user lock and the record of refused credentials.
- A pass runs through `Engine.Run`, one edge through `Engine.RunEdge`. The engine decides whether
  a grant still covers an edge and tears it down. The service holds no copy of that decision.
- `Report.Edges` says which edge each outcome belongs to. That is how a refusal reaches the right
  edge. The error `Run` returns joins them and names none.
- The engine bounds one edge's pass with its own `EdgeTimeout`.

## Triggers

- A scheduled pass every `RECONCILE_INTERVAL`, and one at start. This is the floor. It needs no
  notification to have arrived.
- A push notification calls `Service.Trigger`, which asks for one more full pass and never
  blocks. It reads no calendar id, so it reconciles every edge, the same pass the schedule makes.
  - Calls while one is pending are one request.
  - Two triggered passes start at least `Options.TriggerGap` apart, ten seconds by default.
    The gap is what keeps a stream of notifications from becoming a request rate at the providers.
  - A scheduled pass also answers a request that is still waiting.
- A queued pass over one edge after the API creates it.
- A queued `EnforceGrants` after the API revokes a grant. It runs here because the covered edges
  belong to the grantee, outside the owner's scope.
- Edge deletion runs inside the request. The caller is owed the answer whether the copies went.
- A full queue drops the trigger and logs it. The scheduled pass covers it.

## Rules

- One lock per user covers a pass, a delete and a grant teardown. The engine leaves two passes
  over one edge to its caller.
- `Service.Lock` hands the same lock to `internal/httpapi`. Edge creation holds it for its second
  database scope, so a teardown cannot count the edges of a calendar between that scope's check
  and its write. It is never held across a provider call.
- The lock is a one slot channel, not a mutex. A waiter stops when its context ends, so a delete
  behind a long pass answers at its deadline.
- A provider call never runs inside an open database scope. The binder opens short scopes and
  leaves them before any provider is called.
- `CreateCalendar` runs before the calendar row exists, so the row carries the provider's own
  id from the start. The application role may not update `calendars`.
- After a delete or a teardown, the service deletes the managed calendar rows no edge names.
  The engine removes the calendar at the provider and does not own the table.
- A refused credential is held in memory per edge. A restart forgets it until the next pass.
- `Options.Pusher` is optional. A provider that declares `PushNotifications` gets `Watch` for the
  source calendar of each edge at every pass. `DeleteEdge` calls `Unwatch` when no own edge and no
  grant still names the calendar. A failure is logged and never fails the pass or the delete.
  - `watchUser` binds each edge before the engine binds it again, because the engine's `Run` and
    `RunEdge` leave no hook between bind and reconcile.
  - The second bind is harmless. `Bind` makes no provider call, `Watcher.Watch` does nothing for a
    channel it already holds, and `watchTimeout` caps each edge.
  - The cost is two short database scopes per edge per pass. After a restart, each edge may
    take up to 30 seconds under the user's lock while its channel opens.
- `Connect` and `Disconnect` link and unlink an account through `Options.OAuth`, one entry per
  provider. `NewVerifier`, `AuthURL` and `Connect` take the provider id and answer `ErrNoOAuth`
  for one nobody serves. `Disconnect` picks the entry by the connection's own provider.
  - Connect revokes the grant again when a later step fails, so no grant lacks a row.
  - Disconnect refuses with `ErrConnectionInUse` while an edge or grant names a calendar. Then it
    stops the channels, revokes the token and deletes the rows, in that order. A failed revoke
    keeps the rows. A grant the provider already rejects counts as revoked.
  - An `OAuth.Revoke` that wraps `ErrGrantRemains` has dropped what this side holds and cannot end
    the grant at the provider. Disconnect counts it as done and logs that the grant stays. Connect
    logs it at info level, not as a failed revocation.
- `Binder.OwnerOf` maps a connection id to its owner for every connection the binder has decoded a
  credential for. A connector that rotates its credential mid request writes the new one back
  through it, because only the owner's scope reaches the row.
- A log line never carries a provider error. It carries `reason(err)`, one fixed word picked with
  `errors.Is`, plus the edge, grant and user ids. A test fails if provider text reaches the log.

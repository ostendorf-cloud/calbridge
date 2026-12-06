# internal/sync

`internal/sync` turns a source change into target operations by applying an edge's field mask.
It is the only package meant to know what a detail level means.

## What it owns

- The mapping table: edge id, source event id, target event id, start, end, content hash.
- Recurrence expansion for the case where source and target disagree on a rule.
- The marker that stops calbridge's own writes from being copied onward as source changes.

## Reconcile and teardown

- The full reconcile reads both calendars from the zero sync token. It depends on no stored
  position and no delivered notification.
- The teardown of an edge removes every event it wrote, the edge row included. That holds for
  an edge whose grant was revoked too.
- The teardown removes a managed calendar, its target or its source, only when no other edge
  names it, as source or as target. The calendar then outlives the first teardown and goes with
  the last, whichever edge that is. A calendar the user picked is never removed.
  The check counts the edges of every user, through `EdgeRepository.CountNamingCalendar`, so an
  edge another user holds over a shared calendar keeps it too.
  Check and delete are not one transaction. The caller serialises them per user under the mirror
  lock, which edge creation takes too, so the edges of one user cannot change between the two.
  Two teardowns of the last edges of two users can still both keep the calendar. That leaks it
  and never deletes one in use.
- A mirrored event edited by hand in the target is overwritten on the next reconcile.
- A revoked grant takes the edge with it. See `docs/adr/`.

## Passes over edges

- `Run` is the pass over one user's edges. `RunEdge` is the pass over one. Both bound an edge by
  `Options.EdgeTimeout`.
- `Report.Edges` holds each edge's own outcome, so a caller can tell which edge a refused
  credential belongs to. The error `Run` returns names no edge.
- A caller never copies the grant decision or the teardown. It calls `Run` or `RunEdge`.

## Metrics

- `Options.Recorder` receives the pass result and duration, each applied change and each failed
  edge pass by `provider.Class`. The package imports no Prometheus. `internal/syncmetrics`
  implements it.
- A recorded value is a fixed word, never an id or error text. `docs/concepts/calbridge.md` lists
  the metrics.

## The one edit not overwritten

- A single overridden occurrence in a target that keeps its overrides inside the master's own
  object.
- No id such a provider accepts names it. The pass leaves it to the master's object instead of
  asking for a write the declared capabilities already ruled out.
- An object holding overrides and no master is removed by the master's id, on a reconcile as on
  a teardown.

## Where it runs

- `internal/mirror` runs the engine inside the service. See `internal/mirror/AGENTS.md`.
- `docs/deliberate-gaps.md` lists what is still missing.

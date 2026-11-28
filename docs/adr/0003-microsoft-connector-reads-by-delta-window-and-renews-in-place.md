# 3. The Microsoft connector reads a delta window and renews its subscriptions in place

- Status: proposed
- Date: 2026-11-28
- Concept: `docs/concepts/calbridge.md`
- Related: `docs/adr/0001-overwrite-hand-edited-mirrored-events.md`

## Context

- Issue #11 asks for a Microsoft Graph connector behind `provider.Connector`, with push
  notifications.
- Graph's `calendarView/delta` needs a start and an end, and a delta link keeps the window it was
  created with.
- Graph expands a recurring event through its own series and instance model. The engine's
  recurrence model and the Google connector are a different shape.
- A Graph subscription expires and names a notification address that Graph validates on creation.
- No response from a live tenant was read. Everything below follows the reference pages.

## Decision

- The connector reads `calendarView/delta` over a rolling window of 30 days back and 365 days
  ahead, the engine's own window, and refuses a stored position whose window has half a year left
  or less with `ErrSyncTokenInvalid`.
- The connector declares no native recurrence and no instance writes, and refuses a series, an
  instance, a cancelled event and a floating time with `ErrUnsupported` on a write. A read skips
  the occurrences, exceptions and masters of a series.
- A delta page carries no marker, because the delta function takes no `$expand`. The connector
  reads the marker of each upserted event with one `GET` of that event.
- A subscription lives 48 hours and is extended with a PATCH. A subscription Graph no longer knows
  is created again.
- Every subscription carries its own random `clientState`, compared in constant time on each
  notification. The webhook answers an unknown subscription like a known one.
- The webhook answers the validation handshake by echoing the token as plain text.

## Consequences

- A calendar with recurring events mirrors only its single events until a later issue models the
  series. The user sees fewer events than the source holds.
- A page of changed events costs one extra read per upserted event. `$batch` would cut that.
- A window that nearly ended costs one full read of the calendar, because the engine starts again.
- The 48 hour lifetime is a value chosen below the documented maximum for calendar events, and it
  is not verified against a tenant. A shorter real maximum would make Graph clamp it, and the
  connector keeps what Graph granted.
- A renewal that fails for a lost subscription costs one create. A renewal that fails for any
  other reason shows in the next renewal pass.
- Lifecycle notifications such as `reauthorizationRequired` and `missed` are not handled. A missed
  notification costs a delay, because the reconcile loop reads the calendar anyway.
- Graph numbers no notification, so a replay cannot be told from a fresh one. A replay costs one
  idempotent pass.
- A single event with a zone the translation table does not know fails its whole page.

## Alternatives

- Read by `lastModifiedDateTime` filter: no delta link, no deletions, and a full scan each pass.
- Model recurrence now: a series, its instances and exceptions need engine work that issue #11
  does not own.
- Open a new subscription and stop the old one on each renewal: two subscriptions overlap and
  double every notification for a while, and a PATCH costs one call.
- One `clientState` for the whole deployment: a leaked value would authenticate every subscription.
- Ask for the documented maximum lifetime: the figure is recalled, not read, so a shorter value
  stays safe and costs only more renewals.

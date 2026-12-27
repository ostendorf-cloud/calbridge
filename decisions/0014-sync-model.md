---
status: accepted
date: 2026-12-27
---

# 0014 Sync model

## Context

calbridge writes copies of events into other calendars. [0002](0002-sync-model.md) removed every copy when a connection ends. A person now chooses whether the copies go or stay, and a connection can be paused.

## Options

- Every copy is removed at the end, as in 0002. A target that can no longer be written keeps the connection ending for good.
- The person chooses at the end: remove the copies or keep them. Kept copies are also the way out of a removal that cannot succeed.
- The person also chooses at a pause. It adds little over deleting.

## Decision

- **One direction per connection.** A copy is owned by calbridge. It is overwritten when the source changes, and a change in the target does not travel back.
- **No transitive copies.** A copy is never the source of another copy. The marker is how a reader tells a copy from an event.
- **Marker.** Every copy carries a marker in a hidden property of the target provider: private extended properties at Google, a single-value extended property at Microsoft Graph, an `X-CALBRIDGE-*` property in CalDAV. It holds an opaque copy ID only and never data of the source.
- **Window.** Recurring events are expanded to occurrences. The window is 30 days back and 365 days ahead, and it rolls.
- **`needs_attention` instead of deleting at once.** When a source disappears, is not readable or loses its grant, the copy becomes `needs_attention`. It is removed after 14 days or on user action.
- **A pause stops the 14 days.** A paused connection is not passed and not swept: its copies stay. At the resume the 14 days start again.
- **A connection ends: the person chooses.** Remove, the default: the copies are removed, then the connection. Keep: calbridge forgets the mapping and the connection and calls no provider. The events stay in the target with their marker, so they never become a source.
- While a removal runs, keep can replace remove. Remove never replaces keep.
- **Polling is the floor.** Push notifications of the providers shorten the delay and never replace the periodic sync.
- **Event content is never stored.** It lives in memory during a pass. The store keeps the mapping of IDs, a hash of the mapped fields, the encrypted sync token, times, error codes and counts.

## Consequences

- A person who edits a copy in the target loses the edit at the next sync. The app says so where a connection is made.
- A source that disappears for a short time does not erase the target.
- Occurrences outside the window have no copy.
- Kept copies are no longer updated. Connecting the same two calendars again adds a second set.

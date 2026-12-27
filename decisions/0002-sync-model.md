---
status: superseded
superseded_by: 0014
date: 2026-12-20
---

# 0002 Sync model

## Context

calbridge writes copies of events into other calendars. The rules below decide what a copy is, how it is found again and what happens when a source disappears. They come from the research of the first task and bind the sync engine, the connectors and the rules.

## Options

- Two-way sync with merging. Conflicts need a rule, and a change in a target travels back.
- One direction per connection. A copy is owned by calbridge and a change in the target is overwritten.

## Decision

- **One direction per connection.** A copy is owned by calbridge. It is overwritten when the source changes, and a change in the target does not travel back.
- **No transitive copies.** A copy is never the source of another copy. The marker below is how a reader tells a copy from an event.
- **Marker.** Every copy carries a marker in a hidden property of the target provider: private extended properties at Google, a single-value extended property at Microsoft Graph, an `X-CALBRIDGE-*` property in CalDAV. The marker holds an opaque copy ID only and never data of the source.
- **Window.** Recurring events are expanded to occurrences. The window is 30 days back and 365 days ahead, and it rolls.
- **`needs_attention` instead of deleting at once.** When a source disappears, is not readable or loses its grant, the copy becomes `needs_attention`. It is removed after 14 days or on user action.
- **A connection ends: every copy is removed.**
- **Polling is the floor.** Push notifications of the providers shorten the delay and never replace the periodic sync.
- **Event content is never stored.** It lives in memory during a pass. The store keeps the mapping of IDs, a hash of the mapped fields, the encrypted sync token, times, error codes and counts.

## Consequences

- A person who edits a copy in the target loses the edit at the next sync. The app says so where a connection is made.
- A source that disappears for a short time does not erase the target.
- Occurrences outside the window have no copy, and a connection shows that.

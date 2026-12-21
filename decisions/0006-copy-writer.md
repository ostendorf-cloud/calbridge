---
status: accepted
date: 2026-12-21
---

# 0006 Copy writer

## Context

Decision 0004 left the write side of a connector open. The sync engine writes copies (0002) and needs a neutral way to do it, a key for each source occurrence, a hash it can compare with a target event, and a place for deletes that failed.

## Options

- The engine branches on the provider and writes with its own clients.
- A `connector.Writer` that the Google and Microsoft packages implement, next to the `Reader`.

## Decision

- `connector.Writer` has `Create`, `Update` and `Delete`. It takes a `connector.Copy`: the fields a copy can have and nothing else, so no attendee, reminder or attachment can pass. A provider sends no invitation for a write. The errors are the codes of 0004. `forbidden` on a write means the credential may not write that calendar.
- The engine reads a calendar through `Reader.Changes` without a cursor. A full pass returns the marker of each event, so no second reader exists.
- `source_instance_key` is `Event.ID` of the occurrence. Google puts the original start into the ID of an occurrence, and Graph gives each occurrence a stable ID. A moved series has new IDs, so it is a delete and a create.
- A copy is busy or free. Tentative and out of office show as busy, because Google has no such state and a copy has to read back as it was written. An event marked private shows as busy at every level.
- `content_hash` is SHA-256 over the copy ID and the mapped fields. The copy ID is the salt. The zone is not hashed, because a provider may give a zone back under another name. Text is compared without the space around it.
- A pass lists the target window and compares the hash of each target event with the hash of the source mapping. A hand edit is overwritten, a missing event is created again, and an event with a marker but no saved ID is found again by its marker.
- The state `removing` is the queue of deletes. No queue table exists. `Pass`, `Sweep` and `End` retry every copy in that state.
- A target that answers `forbidden` to a write ends in the engine code `target_not_owned`. At Google the scope `calendar.events.owned` reaches only calendars the person owns, and a fallback to the wider scope is not made.
- Retry-After longer than one minute ends a pass at once with `rate_limited`. A shorter one is waited for, up to five attempts for one call.

## Consequences

- A new provider implements `Reader` and `Writer`, and the engine does not change.
- A Google person with write access to a shared calendar cannot use it as a target until a decision widens the scope.
- The connect flows ask for the write scopes. A grant without them is a reader, derived from its stored `scopes`: it reads and syncs, and a write through it ends in `write_not_granted`.

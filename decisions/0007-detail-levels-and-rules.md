---
status: accepted
date: 2026-12-21
---

# 0007 Detail levels and per-event rules

## Context

A connection sets how much of an event a copy shows (0001). The target of a copy is often a calendar that other people read, so a field that leaks cannot be taken back. One place must build the copy, and a test must show that no other field of the source passes.

## Options

- **Ceiling.** (a) No rule raises a level. (b) Any rule raises, without a bound. (c) Only a title-word rule raises, bounded by a `max_level` the owner sets. Chosen: (c). The owner of the connection answered this, and a word in the title is the one signal that a person puts there on purpose.
- **Conflicts.** (a) The first matching rule wins. (b) The most restrictive result wins, except for the one bounded raise. Chosen: (b), so the order of the rules cannot leak an event.
- **Private events.** (a) A raising rule does not apply to them and they keep the level. (b) They are busy at every level, as 0006 says. Chosen: (b), which keeps the stricter guarantee of 0006.

## Decision

- **One function builds a copy.** `projection.Project(level, event)` in `internal/projection` builds a `Copy` field by field from an allow-list. `Copy` has six fields and no reference to the source event. An unknown level gives the busy copy.
- **Fields of a copy by level.**
  - `busy`: the fixed title `Busy`, start, end and the all-day flag.
  - `title`: the same, with the title of the event instead of `Busy`.
  - `details`: the same as `title`, plus description and location.
- **Times** are copied at every level, as instants in UTC. An all-day copy carries the date at UTC midnight and the all-day flag. The name of the source time zone is not copied.
- **Never copied** at any level: the ID, the iCalUID, the ID of the series, the organizer, the attendees, the categories, the extended properties, the event URL, the conference link, the attachments and the color. The free/busy flag and the reminders of a copy are set by the writer of the target.
- **Rules.** A connection has rules in `position` order. A rule has a match and an action (`skip`, `busy`, `title`, `details`). The match extends the `match` of `connection_rules` in 0001 with `private` and `all_day`. Its fields are `private`, `all_day`, `weekend` and `title_word`. Every set field must hold, and a match with no field is invalid.
- **Weekend** is judged from the start of the event in the IANA time zone of the event, and in UTC when the zone is empty or unknown. An all-day event uses its start date as the connector gives it (midnight UTC) and ignores the zone, so a zone west of UTC cannot move it to the day before.
- **Title word** matches a whole word, ignoring case. The title is split at every character that is not a letter or a digit. `lunch` matches "Lunch break" and not "Lunchroom".
- **Conflict order**, over all matching rules:
  1. A `skip` wins: no copy.
  2. Else the lowest level of the rules that lower the level.
  3. Else the highest level of the rules that raise it, capped at the ceiling.
  4. Else the level of the connection.
- **Ceiling.** A connection has `level` and `max_level`, and `max_level` is not below `level`. It defaults to `level`. Only a rule with a title word can raise the level, and never above `max_level`. The owner of the connection sets `max_level`.
- **Private events are busy at every level**, as [0006](0006-copy-writer.md) says. An event whose visibility is private or confidential gets the level `busy` from `Decide`, whatever the level of the connection and its rules. A `skip` still wins and gives no copy.
- **Fail closed.** An invalid connection skips every event. Callers validate when they save a connection.

## Consequences

- The guarantee: a copy holds only the fields of its level. Every other source field never reaches the target. The test `TestProjectCanary` fills every field of the event by reflection, so a field added later is covered, and fails when a canary shows up where its level does not allow it. `TestCopyFields` fails when a field is added to `Copy`. `FuzzProject` runs in `check:fuzz`.
- A new field in a copy is a change to this record.
- `projection.Apply` gives the copy that the sync pass writes and hashes. Wiring it into the engine, the tables of rules, the API and the interface are later tasks.

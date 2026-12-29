---
status: accepted
date: 2026-12-29
---

# 0020 Calendars gone at the provider

## Context

A provider stops listing a calendar when someone deletes it or withdraws access. A single incomplete answer could also hide a calendar. Removing its copies could erase the only schedule the recipient can still see.

## Options

- Treat an absent calendar like a read failure and remove its copies after 14 days.
- Confirm the absence on a second poll and leave the copies until someone acts.

## Decision

A calendar counts as gone after two consecutive complete lists omit it. The polls must be at least half the server sync interval apart. Failed or partial lists and connecting an account do not count as misses. Any complete list that includes the calendar clears the miss.

Calbridge deletes an unused calendar. If a connection or share still uses it, Calbridge keeps the calendar and its settings, marks it unavailable and stops reading it.

This extends [0014](0014-sync-model.md). The 14 days stop at the first miss of either calendar. After a confirmed absence they start again when the calendar returns. Ending a connection or share and lowering the level of a share still work as before.

This extends [0017](0017-shared-calendar-sources.md). The receiver learns that the shared source is gone. Its name, ID and other details stay private.

## Consequences

Calbridge polls the list even when the account has no tracked calendar. A retained calendar can resume syncing under its existing ID. A deleted calendar that returns gets a new ID.

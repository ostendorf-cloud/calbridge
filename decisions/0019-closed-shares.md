---
status: accepted
date: 2026-12-29
---

# 0019 Closed shares

## Context

An ended share or an expired offer can remain on the Calendars page indefinitely. Both people need to know about outstanding copies.

## Options

- Let one person remove the entry for both. The other person could lose an entry they still need.
- Let each person remove their own entry and limit how long the service keeps the row.

## Decision

This extends [0005](0005-sharing.md) and [0017](0017-shared-calendar-sources.md). Once the copies are gone, either side can hide its own entry. An unaccepted offer has only the offering side. Expired offers count as closed.

Hourly cleanup deletes a closed row once every side has hidden it and it is at least 24 hours old, or 90 days after it ended or expired. Both paths wait for the connection to be gone.

## Consequences

The daily offer limit still counts withdrawn offers. The export includes hidden entries until deletion. Hiding and purging leave the audit trail intact.

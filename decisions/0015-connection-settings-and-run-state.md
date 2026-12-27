---
status: accepted
date: 2026-12-27
---

# 0015 Connection settings and run state

## Context

[0001](0001-data-model.md) fixes the fields of `connections` and `connection_rules`. A person also needs the highest level of [0007](0007-detail-levels-and-rules.md), the choice about the copies of [0014](0014-sync-model.md), and when a connection ran and why it failed. A pass holds the lock of its connection row for up to 5 minutes, so a pause or a delete would wait that long.

## Options

- Run state as columns of `connections`. The lock of a pass then blocks every change of a person.
- Run state in a table of its own, whose row the pass locks. A change of a connection does not wait.

## Decision

- `connections` gets `max_level` (`NULL` means `level`) and `keep_copies`, only true while `ending`. It gets `UNIQUE (organization_id, id)` for the keys below.
- `connection_rules`: `id`, `organization_id`, `connection_id`, `position`, `match`, `action`, `created_at`, `updated_at`.
- `connection_sync_state`: `connection_id`, `organization_id`, `last_run_at`, `last_synced_at`, `last_error_code`, `last_error_side` (`source` or `target`), `created_at`, `updated_at`. One row for each connection.
- A claim locks the row of `connection_sync_state` and skips a locked one. The API writes that row when it creates the connection, and never after.
- Both new tables have `organization_id` and row-level security.
- An organization has at most 20 connections, those that are ending included. The operator sets the number.
- The error codes are a closed list: `reauthorize`, `forbidden`, `not_found`, `target_not_owned`, `write_not_granted`, `rate_limited`, `unavailable`, `invalid_response`, `unfinished`, `internal`. No provider text is stored.

## Consequences

- A change can arrive while a pass runs. The pass reads the connection again when it starts.
- A new error code is a change to this record and to the contract.
- During an update, a server of the release before may still end a connection by removing its copies, although the person chose to keep them. This needs both versions running at the moment of the delete.

---
status: accepted
date: 2026-12-28
---

# 0017 Shared calendar sources

## Context

[0005](0005-sharing.md) leaves the calendars of a share open. Each person must control access to their own calendars.

## Options

- Let the receiver choose the source. This reveals the sharer's calendar list.
- Let each person choose their own calendar. The receiver can use a share without seeing the source calendar's name.

## Decision

The sharer binds one tracked source when offering or later, even after acceptance. Only the sharer sets the level. The receiver accepts by token and can connect the bound share to one writable target. Changing either endpoint requires a new share.

This extends [0001](0001-data-model.md) and [0015](0015-connection-settings-and-run-state.md). The share references the source in the offering organization. The connection references the share, receiver and source together. The receiver owns the connection, mappings and run state. The connection counts against the receiver's limit through cleanup.

The following exceptions supersede only the corresponding provisions of the linked decisions.

- [0005](0005-sharing.md). Both sides see availability, connection state and trouble. Each sees only its own error codes. Before acceptance only the offer email may show the recipient the name of the bound source calendar. The page and API may show that name only after acceptance. The source ID stays private. Only the receiver sees the connection ID. Binding and connecting each add one audit entry per known side with the share as subject.
- [0007](0007-detail-levels-and-rules.md). The share level fixes the ceiling. Neither side sets rules. Even skipping events by title could reveal a private word.
- [0014](0014-sync-model.md). Neither side can pause or keep copies. A downgrade queues removal before rebuilding, even when the source is unreadable. Either person can end sharing. Deleting the connection also ends sharing. The worker retries removal with the target grant and releases the binding after cleanup.
- [0010](0010-account-deletion-in-two-phases.md). Phase one ends incoming and outgoing shares. Deletion waits for cleanup on both sides. The seven-day deadline and audit retention still apply. Export version 3 identifies a shared source by its share ID.

## Consequences

A provider call already in progress can finish after a change. The worker reconciles its result on the next pass. After the deletion deadline the receiver may have to remove copies manually.

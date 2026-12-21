---
status: accepted
date: 2026-12-20
---

# 0004 Connector interface

## Context

calbridge reads calendars of Microsoft 365 first, then Google and CalDAV. Each provider needs the same few steps: connect, renew a token, list calendars, read changes. The sync engine must not know which provider it talks to. Decisions 0001 and 0002 fix where credentials live and that event content stays in memory.

## Options

- One interface per provider, defined by the provider package. The engine then branches on the provider.
- One neutral interface in `internal/connector`, implemented by every provider. A provider that does not fit gets a new method through a new record.

## Decision

- A provider is a Go package under `internal/connector/<provider>` that implements `connector.Authorizer` and `connector.Reader`.
- Credentials and cursors are values. The provider returns them, the caller stores them encrypted (0001). The provider has no database access.
- Event content is returned in memory only (0002). A provider never writes it to disk or to a log.
- Errors are a closed set of codes (`reauthorize`, `forbidden`, `not_found`, `throttled`, `unavailable`, `invalid_response`), never provider text. `status_reason` and `last_error_code` take a code as it is.
- A `Reader` never refreshes. `reauthorize` from a `Reader` means the access token was rejected: the caller refreshes once and repeats the call. `reauthorize` from `Refresh`, or from the repeated call, means the grant is gone and the person connects again.
- An expired cursor is not an error: `Changes` starts a full pass and sets `Full`.
- Tokens use `config.Secret`, so they never reach a log line or JSON.

## Consequences

- The sync engine, the Google provider and the CalDAV provider build against `internal/connector` alone.
- A provider hides its own retry and throttling rules and reports only the final code.
- Writing events needs a `Writer` interface and its own record. Amended by [0006](0006-copy-writer.md).

---
status: accepted
date: 2026-12-29
---

# 0018 Missing permission to read calendars

## Context

A person can finish the consent at Google or Microsoft without allowing Calbridge to read calendars. The connect then ended in `connect_failed` or `provider_unavailable`, and neither says what to do. [0004](0004-connector-interface.md) closes the set of error codes, and [0013](0013-web-app.md) gives the app only a code on failure.

## Options

- Reuse `forbidden`. Microsoft already returns it for a credential that cannot be renewed and for a wrong client.
- One callback value for both providers plus a query parameter with the provider. This changes the callback URL of 0013.
- One connector code, and one callback value for each provider.

## Decision

- `connector.Authorizer.Exchange` may return `calendar_read_required`, which extends the codes of 0004. No other method returns it, and no grant or calendar stores it.
- It needs a scope list that names no scope for reading calendars. At Google a missing list stays `invalid_response`. At Microsoft a missing list passes, and Graph decides at the first listing.
- A credential that is malformed or cannot be renewed keeps its own code, also when the read scope is missing.
- The callback turns the code into `google_calendar_read_required` or `microsoft_calendar_read_required` and stores nothing. The URLs of 0013 stay.
- A grant that reads and cannot write is still stored, as [0006](0006-copy-writer.md) says.

## Consequences

- The app can name the missing permission and link to the right provider.
- A new provider with a consent page needs its own value in `ConnectError`.
- A failed listing stays `provider_unavailable`, because it does not prove what the person allowed.

---
status: accepted
date: 2026-12-21
---

# 0007 Poll interval of a grant, and the iCloud provider

## Context

Decision 0001 fixes the fields of `calendar_grants`, and decision 0002 makes polling the floor of every sync. The poller reads every tracked calendar on one interval of the server. iCloud has no OAuth and no push for other apps: a person connects with an Apple ID and an app-specific password, and calbridge polls CalDAV on `caldav.icloud.com`. A person may want to read an iCloud account less often than the server default, to spare the servers of Apple, so the interval needs to be a setting of the grant.

## Decision

- **`calendar_grants.poll_interval_seconds`** is an integer, null or between 300 and 86400. Null means the interval of the server (`CALBRIDGE_SYNC_INTERVAL`), so the grants of Google and Microsoft read as before. A new iCloud grant gets 900 (15 minutes) unless the request names one.
- **The interval is "at least".** The poller still ticks on the interval of the server. A grant with its own interval is read at the first tick at or after that time since its last read, less half a tick, the same slack the server interval has. An interval shorter than the tick is the tick.
- **No backoff yet.** After an error the grant is tried again at the next tick, as every provider is today. A provider honors `Retry-After` and backs off inside one call. A back-off across ticks needs the time of the last try and is a task of its own.
- **`icloud` is a provider** of `calendar_grants`. `provider_account_id` is the path of the CalDAV principal, `provider_email` is the Apple ID in lower case and `scopes` is empty.
- **The credential** is the Apple ID in `Credential.Username` and the app-specific password in `Credential.AccessToken`. It is sealed as every credential is (0001), with the purpose `credential`. It has no expiry: the connector says `reauthorize` for a 401, and its `Refresh` says it again, so the poller sets the grant to `needs_attention` with the reason `reauthorize` and leaves it alone until the person replaces the password. The set of reasons stays closed (0004): iCloud adds none.
- **A 403** on a calendar is the code `forbidden` in `last_error_code` of that calendar. It does not change the grant.
- **A credential is checked before it is stored.** Create and replace run a live discovery on iCloud first. A refused credential stores nothing. Replacing a credential needs the same principal as the grant.
- **The connector takes no host from a stored value.** The ID of a calendar is its path. Every call finds the home set again, which can live on a partition host (`pNN-caldav.icloud.com`). The client sends the credential only to the host of the base address and its partition hosts, and follows redirects itself.
- **The provider is a `Reader` and a `Writer`** (0004, 0006-copy-writer). `Create`, `Update` and `Delete` write the copy as `<calendar>/<copyID>.ics`, with the marker `X-CALBRIDGE-COPY-ID` of 0002, and `Create` returns that path, the ID the Reader gives the event. `Create` is unconditional, so a repeat after a lost answer replaces the copy. `Update` sends `If-Match: *`: a resource that is gone answers `not_found`. Times are written in UTC, because a zone needs a `VTIMEZONE`. The `ReadOnly` flag of the engine is never set for iCloud: an app-specific password has no read-only scope.

## Consequences

- Decision 0001 gets one more field and one more provider. Its other fields stay as they are.
- A person who changes the Apple password revokes every app-specific password, so the grant goes to `needs_attention` at the next read.
- The claims about the limit of 25 app-specific passwords, the revocation and the behavior of the sync token are not yet checked against an account. The manual acceptance of the connector does that.

---
status: accepted
date: 2026-12-22
---

# 0012 Microsoft change notifications on the push channels

## Context

Decision 0002 makes polling the floor and lets push shorten the delay. Google push channels exist: `connector.Watcher`, the table `push_channels`, the package `internal/push` and a webhook under `/v1/push`. Microsoft Graph has the same thing under another name, a subscription, with three differences. Graph refuses a second subscription for the same resource, so one is renewed in place. It names the subscription itself and sends that ID with each notification. It sends lifecycle notifications.

## Options

- A design of its own for Microsoft: its own interface, table and webhook, with the poller reading a marked calendar.
- One design for every provider: extend the Google one where Graph differs.

## Decision

One design. A Graph subscription is a push channel.

- `connector.Watcher` gets `RenewChannel`. A provider that cannot renew answers `ErrNoRenewal`, and its channel is replaced as before. Google answers that.
- `push_channels` takes the provider `microsoft`. `provider_resource_id` holds the subscription ID and `token_hash` the SHA-256 of the `clientState`.
- One keeper runs for each provider with push on. The rules of which calendar is watched and when a channel is due are the same.
- The webhook is `POST /v1/push/microsoft`. It answers `204` to every notification, has the rate limit of the Google webhook and reads at most 1 MiB. It never reads the content of a notification.
- All subscriptions a body names are looked up in one query, at most 100 different ones, so an unauthenticated body costs one query. The `clientState` is compared in constant time, against a fixed hash for an unknown subscription.
- A verified notification starts a pass of the connections through `push.Trigger`. `reauthorizationRequired` also makes the channel due, and `subscriptionRemoved` deletes it, so the keeper makes a new one.
- `CALBRIDGE_MICROSOFT_PUSH` is off by default and needs an `https` `CALBRIDGE_API_URL`, as `CALBRIDGE_GOOGLE_PUSH` does.

## Consequences

- A further provider with push extends the same interface and table.
- A lifecycle notification is acted on at the next tick of the keeper, one sync interval at most. A change meanwhile is found by polling.
- Graph allows one subscription for each calendar and app. A second grant of the same account is polled only. A subscription that is left over at Graph blocks a new one until it expires, at most about three days, and the calendar is polled only meanwhile. That happens to a reconnected account, to a resumed connection whose subscription could not be stopped when it was paused, and after the transaction of the keeper rolled back although Graph had created the subscription.
- Removing a whole grant deletes the rows and not the Graph subscriptions. They expire, and their notifications are ignored.

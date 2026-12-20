<div align="center">

<h1>calbridge</h1>

**Syncs calendars across Microsoft 365, iCloud and Google, one direction per connection.**

[![license](https://img.shields.io/badge/license-Elastic--2.0-00656e?style=flat-square&labelColor=24292f)](LICENSE)
[![CI](https://img.shields.io/github/actions/workflow/status/ostendorf-cloud/calbridge/check.yaml?label=CI&style=flat-square&labelColor=24292f)](https://github.com/ostendorf-cloud/calbridge/actions/workflows/check.yaml)

**[🔒 Security](SECURITY.md)** · **[🤝 Contributing](CONTRIBUTING.md)**

</div>

---

## ✨ What it is

calbridge writes copies of events from one calendar into another, across providers. A person draws a connection from a source calendar to a target calendar and sets what the target gets: busy only, the title without details, or all details without attendees. calbridge owns the copies: it overwrites them when the source changes and removes them when the connection ends.

Accounts are by invitation. The data model separates every account's data from the first migration, so the service can open later without a rebuild.

## 🚧 Status

Base only. This version holds:

- the Go API with health, readiness and metrics,
- the first migration with accounts, organizations and invitations,
- the invitation model and the operator command that creates, lists and revokes invitations.

- the Microsoft 365 connector, which can read a calendar: sign-in with the authorization code flow and PKCE, token renewal, the calendar list and the changes of a calendar over the rolling window. `calbridge-server connector-check microsoft` checks it against a real tenant.

- the Google calendar connector, which reads with the read-only scope: sign-in with the authorization code flow and PKCE, token renewal, the calendar list and the changes of a calendar over the rolling window. `calbridge-server connector-check google` checks it against a real account.
- the tables for connected accounts, their calendars and the sync state, with the credentials and sync tokens encrypted with AES-256-GCM under rotating keys.
- the poller in `serve`, which reads every tracked calendar on an interval (`CALBRIDGE_SYNC_INTERVAL`, 5 minutes by default) and stores only the encrypted sync token, the time of the read, an error code and a count of the events. It never stores or logs event content.

Not there yet: the connect endpoints that create a grant from a browser sign-in, push notifications, writing events, sign-in and the web app. The decision records in [`decisions/`](decisions) fix the model the next steps build on.

## 🛠️ Development

You need [mise](https://mise.jdx.dev) and a container engine (Podman by default, `COMPOSE="docker compose"` for Docker).

```sh
mise install
task dev      # PostgreSQL and the migrations through Compose, the API on the host with reload
task up       # the built image through Compose
task check    # every check
```

The API listens on `http://localhost:8080`: `GET /healthz`, `GET /readyz` and, on port 9090, `GET /metrics`. The settings are in [`.env.example`](.env.example).

### Create an invitation

Invitations are links the operator hands over. Only the hash of the token is stored, and the link is printed once.

```sh
CALBRIDGE_DATABASE_URL=... CALBRIDGE_APP_URL=http://localhost:3000 \
  go run ./cmd/server invite create --email anna@example.org --note "for Anna"
docker compose exec api /calbridge-server invite list
docker compose exec api /calbridge-server invite revoke <id>
```

An invitation is valid for 14 days unless `--ttl` says otherwise (at most 90 days).

### Register the Microsoft app and check the connector

1. In the Microsoft Entra admin center, register an application. Choose the account types the tenant policy allows.
2. Add the platform "Mobile and desktop applications" or "Web" with the redirect `http://localhost:8765/callback` for the check. The API's own redirect is `<CALBRIDGE_API_URL>/v1/connect/microsoft/callback`.
3. Add the delegated Microsoft Graph permissions `offline_access`, `User.Read` and `Calendars.Read`. A tenant may need an administrator to approve them.
4. Create a client secret and set `CALBRIDGE_MICROSOFT_CLIENT_ID`, `CALBRIDGE_MICROSOFT_CLIENT_SECRET` and, to limit the sign-in to one tenant, `CALBRIDGE_MICROSOFT_TENANT` (default `common`).
5. Run the check. It prints an address, you sign in, and it prints the account, the calendars and the counts of a full pass and of a second pass with the delta link. It prints no event content and stores nothing.

```sh
go run ./cmd/server connector-check microsoft --calendar <id>
```

`--port` changes the port of the redirect (default 8765). Without `--calendar` the check reads the default calendar of the account.

### Register the Google app and check the connector

1. In the Google Cloud console, create a project and enable the Google Calendar API.
2. Set up the OAuth consent screen. Add the scopes `openid`, `email` and `https://www.googleapis.com/auth/calendar.readonly`. calbridge asks for nothing else and never writes to a calendar.
3. Create an OAuth client of the type "Web application". Add the redirects `http://localhost:8765/callback` for the check and `<CALBRIDGE_API_URL>/v1/connect/google/callback` for the API.
4. Set `CALBRIDGE_GOOGLE_CLIENT_ID` and `CALBRIDGE_GOOGLE_CLIENT_SECRET`. A connector also needs the encryption keys below.
5. Run the check. It prints an address, you sign in, and it prints the account, the calendars and the counts of a full pass and of a second pass with the sync token. It prints no event content and stores nothing.

```sh
go run ./cmd/server connector-check google --calendar <id>
```

`--port` changes the port of the redirect (default 8765). Without `--calendar` the check reads the primary calendar.

While the app has the publishing status **Testing**, Google expires every refresh token after 7 days. The poller then finds the grant dead, sets it to `needs_attention` with the reason `reauthorize` and skips it until the person connects again. An app in production status does not have this limit. A token that the person revoked ends the same way.

### Encryption keys

A connector stores the credentials of connected accounts, and the poller stores a sync token for each calendar. Both are encrypted with AES-256-GCM. The associated data is the organization, the row and the purpose, so a ciphertext does not open in another row. The keys come from two settings:

```sh
CALBRIDGE_ENCRYPTION_KEYS=2026-12:$(openssl rand -base64 32)
CALBRIDGE_ENCRYPTION_KEY_ID=2026-12
```

`CALBRIDGE_ENCRYPTION_KEYS` holds pairs `id:key` separated by commas, and `CALBRIDGE_ENCRYPTION_KEYS_FILE` reads them from a file. A key is 32 bytes in standard base64. `CALBRIDGE_ENCRYPTION_KEY_ID` names the key that seals new data. The server does not start with a connector and without them.

To rotate a key:

1. Create a new key and add it to `CALBRIDGE_ENCRYPTION_KEYS`. Keep the old one.
2. Set `CALBRIDGE_ENCRYPTION_KEY_ID` to the new ID and restart the server.
3. Wait for the poller. It seals each sync token again with every pass and moves a credential to the current key.
4. Check that the old key seals nothing, and then remove it:

```sql
SELECT (SELECT count(*) FROM calendar_grants WHERE credential_key_id = 'old') AS credentials,
       (SELECT count(*) FROM calendar_sync_state WHERE sync_token_key_id = 'old') AS sync_tokens;
```

A grant that needs attention is not read, so its credential keeps the old key until the person connects again. A credential or a token whose key is missing does not open. The grant then shows `needs_attention` with the reason `credential_unreadable`, and a sync token that does not open is dropped, so the calendar gets a full pass. Losing every key means every person connects again.

## 📄 License

[Elastic License 2.0](LICENSE)

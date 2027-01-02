<div align="center">

<h1>Calbridge</h1>

**Syncs calendars across Microsoft 365, iCloud and Google, one direction per connection.**

[![license](https://img.shields.io/badge/license-Elastic--2.0-00656e?style=flat-square&labelColor=24292f)](LICENSE)
[![CI](https://img.shields.io/github/actions/workflow/status/ostendorf-cloud/calbridge/check.yaml?label=CI&style=flat-square&labelColor=24292f)](https://github.com/ostendorf-cloud/calbridge/actions/workflows/check.yaml)

**[🔒 Security](SECURITY.md)** · **[🤝 Contributing](CONTRIBUTING.md)**

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="apps/landing/public/screens/hero-en-US-dark-1440.webp">
  <img src="apps/landing/public/screens/hero-en-US-light-1440.webp" alt="The connections graph shows which calendars copy events to each other and the status of each connection.">
</picture>

</div>

---

## ✨ What it is

Calbridge copies events from one calendar into another across providers. Each copy shows the start, end and all-day status. Choose Busy for the fixed title “Busy”, Title for the event title or Details to include the location and description too. Private events stay at Busy. Calbridge overwrites edits to copies. When you delete a connection between your own calendars, you can keep or remove the copies. Ending a shared connection always requests removal.

Accounts are by invitation. The data model separates every account's data from the first migration, so the service can open later without a rebuild.

## 🚧 Status

In development. Sign-in, connecting calendar accounts and connections between your own calendars work, in the web app and through the API. This version holds:

- the Go API with health, readiness and metrics,
- the first migration with accounts, organizations and invitations,
- the invitation model and the operator command that creates, lists and revokes invitations,
- the web app in [`apps/app`](apps/app): sign-in, an invitation page, the calendars page, which connects Google, Microsoft 365 and iCloud accounts, a connections page, which creates, changes, pauses and deletes connections, a shares page, which offers calendars and lists the shares you offered and received, and settings with account export and deletion. It speaks English and German and has a light, a dark and a system color mode.
- the Google stub, a fake Google for local runs and tests. It signs in anyone who types an e-mail address and never runs in production.
- the Microsoft stub, a fake Microsoft 365 (sign-in and Graph) for local runs and tests. It signs in anyone who types an e-mail address and never runs in production.
- the landing page for `calbridge.de`, with an imprint and a privacy page, and the documentation for `docs.calbridge.de`, both in English and German, each as a container image.
- the Helm chart in [`charts/calbridge`](charts/calbridge), which installs the API, the migration, the web app and on request the landing page and the documentation into Kubernetes.
- account deletion and export as an operator command, also for an account with connected calendars (decision [0010](decisions/0010-account-deletion-in-two-phases.md)).

- the Microsoft 365 connector, which can read a calendar: sign-in with the authorization code flow and PKCE, token renewal, the calendar list and the changes of a calendar over the rolling window. `calbridge-server connector-check microsoft` checks it against a real tenant.
- sign-in with one OpenID Connect issuer such as Keycloak, alone or alongside the other providers.
- the sign-in with Google (OpenID Connect with PKCE) that ends in a server-side session cookie. An invited person registers on the first sign-in.
- the sign-in with Microsoft on the same sessions, which accepts an address only when Microsoft marks it as verified.
- the sign-in with a passkey (WebAuthn): a signed-in person adds passkeys, and a passkey signs in without a provider. It never registers an account. The relying party ID is the host of `CALBRIDGE_APP_URL`, and the origins are `CALBRIDGE_ALLOWED_ORIGINS`.
- the sign-in with Apple (OpenID Connect with the scope `email`) on the same sessions.

- the Google calendar connector, which reads calendars with the scope `calendar.readonly` and writes copies with `calendar.events.owned`: sign-in with the authorization code flow and PKCE, token renewal, the calendar list and the changes of a calendar over the rolling window. `calbridge-server connector-check google` checks it against a real account.
- the routes `GET /v1/connect/{provider}/start` and `/callback`, which connect a Google or a Microsoft 365 account from the browser.
- the tables for connected accounts, their calendars and the sync state, with the credentials and sync tokens encrypted with AES-256-GCM under rotating keys.
- the poller in `serve`, which checks which calendar accounts are due every `CALBRIDGE_SYNC_INTERVAL` (5 minutes by default), reads their tracked calendars and stores only the encrypted sync token, the time of the read, an error code and a count of the events. It never stores or logs event content.
- the iCloud connector, which reads over CalDAV with an Apple ID and an app-specific password: discovery with partition hosts, the calendar list with roles, `sync-collection` with the ctag and a full listing as fallback, and the writes of a copy with its marker (it is a `Reader` and a `Writer`, and an app-specific password always allows writes, so an iCloud grant is never read-only). The routes `POST /v1/grants/icloud`, `PUT /v1/grants/icloud/{grant_id}/credential` and `PATCH /v1/grants/{grant_id}` connect an account, replace a rejected password and set the read interval of a grant (15 minutes by default, between 5 minutes and 24 hours). A rejected password puts the grant into `needs_attention` with the reason `reauthorize`. iCloud is on when the encryption keys are set.

- the sync engine in `internal/syncengine`, which keeps copies in sync within the sync window and overwrites edits to them. If reading the source fails for 14 days, Calbridge removes the affected copies. The first complete poll that omits the source or target calendar pauses that timer. If a second complete poll confirms the absence at least half a server interval later, sync stops and copies stay until you act or the calendar returns. On return, sync resumes with the previous settings and the 14 days start over. `serve` runs the engine through `internal/syncworker` on `CALBRIDGE_SYNC_INTERVAL` for every active connection, and ends the connections that are ending. A Google target must be a calendar the person owns, because the scope `calendar.events.owned` reaches no other: a target with the role writer ends in the code `target_not_owned`.
- the detail levels and per-event rules as a tested Go package (`internal/projection`). The sync engine applies the level, the highest level and the rules of a connection.

- Google push channels, off by default (`CALBRIDGE_GOOGLE_PUSH=true`, which needs an `https` `CALBRIDGE_API_URL`). A watch channel for every Google calendar that is the source of an active connection makes a notification start a sync pass of its connections within seconds. A channel is renewed before it ends. Polling stays the floor and is not changed.
- Microsoft change notifications, off by default (`CALBRIDGE_MICROSOFT_PUSH=true`, which needs an `https` `CALBRIDGE_API_URL`). They use the same push channels: a subscription for every Microsoft calendar that is the source of an active connection, renewed in place, with the lifecycle notifications of Microsoft.

You can also offer one tracked source calendar and choose its level. After accepting the link, the other person can connect it to one writable calendar of their own. Either person can end the share. Calbridge then removes the copies. Each person can clear the ended share from their own list once the copies are gone. A shared connection has no rules, pause or option to keep copies.

Shared targets and iCloud push notifications are still open. The decision records in [`decisions/`](decisions) fix the model the next steps build on.

## 🛠️ Development

You need [mise](https://mise.jdx.dev), which brings Go, Node and pnpm, and a container engine (Podman by default, `COMPOSE="docker compose"` for Docker).

```sh
mise install
pnpm install
task dev      # PostgreSQL, the Google and Microsoft stubs and the migrations through Compose, the API and the web app on the host with reload
task up       # the built images through Compose, the web app included
task check    # every check
```

The web app, the landing page and the documentation are Nuxt apps in one pnpm workspace. Run `task install:web` once, then:

```sh
task dev:app       # the web app with reload, http://localhost:3000 (task dev runs it)
task dev:landing   # the landing page with reload, http://127.0.0.1:3200/en-US
task dev:docs      # the documentation with reload, http://127.0.0.1:3100
```

`task up` builds the sites as images and serves them on the same ports. The pages of the documentation are in [`docs/`](docs).

Use `localhost` for the web app, the API and the stub, and no other host name: the session cookie is bound to the host. The web app listens on `http://localhost:3000`, the Google stub on `http://localhost:8090`, the Microsoft stub on `http://localhost:8091` and PostgreSQL on 5432. The API listens on `http://localhost:8080`: `GET /healthz`, `GET /readyz` and, on port 9090, `GET /metrics`. Every setting is in the [reference](docs/04.reference/1.settings.md), and [`.env.example`](.env.example) lists them with their comments.

### Create an invitation

Invitations are links the operator hands over. Only the hash of the token is stored, and the link is printed once.

```sh
CALBRIDGE_DATABASE_URL=postgres://calbridge_api:... CALBRIDGE_APP_URL=http://localhost:3000 \
  go run ./cmd/server invite create --email anna@example.org --note "for Anna"
docker compose exec api /calbridge-server invite list
docker compose exec api /calbridge-server invite revoke <id>
```

The API and the migrations use two URLs and two roles. `CALBRIDGE_DATABASE_URL` is the URL of the role `calbridge_api`, which owns no table and has no `BYPASSRLS`, so the row-level security policies bind it. `CALBRIDGE_MIGRATION_DATABASE_URL` is the URL of the owner of the tables and only `migrate` reads it. The operator creates `calbridge_api` before the first migration. The migrations grant it its rights.

The link has the form `APP_URL/invite#<token>`. The token is in the fragment, so no server log sees it.

### Sign in locally

Open an invitation at `http://localhost:3000`. Request a confirmation code and open [Mailpit](http://localhost:8025) in another tab. Copy the code to the invitation, choose **Create account** and enter the invited address and a password. Use that password or an email link to sign in again. Provider sign-in and passkeys require HTTPS. The Microsoft stub handles calendar access.

The flags of `invite create` are in the [reference of the commands](docs/04.reference/2.commands.md).

### Delete or export an account

Open **Your account** from the menu under your name and select **Export data** before you delete your account. Under **Delete account**, prove again that it is you, then confirm within 30 minutes on the page linked by email. Without mail or a verified address, deletion starts immediately. Operators use the same cleanup without email confirmation.

```sh
docker compose exec api /calbridge-server account export <id> > account.json
docker compose exec api /calbridge-server account delete <id> --yes
```

`export` writes JSON (`version` 4): the account, its organizations, its identities, the invitations it redeemed, its shares and its audit entries, and its calendar accounts, calendars and connections. It identifies a shared source by its share ID and holds no credential. `delete` removes the account with everything that belongs to it and cannot be undone. Without `--yes` it does nothing. An account without a calendar account is deleted at once and the command prints `deleted`. For an account with calendar accounts the command prints `deletion started`: it signs the person out and ends the connections, and the running server then removes the copies from the target calendars, revokes Google access unless another account uses the same Google account and deletes the rows. That needs `serve` to run with the connectors configured, and it finishes within 7 days at most: after that the rows go even when a copy or a token is left. Microsoft and iCloud access the person removes at the provider. Deleting the account also removes its shares from the other person’s list. Its audit rows about the deleted account are purged 90 days after the deletion.

### Register the Microsoft app and check the connector

1. In the Microsoft Entra admin center, register an application. Choose the account types the tenant policy allows.
2. Add the platform "Mobile and desktop applications" or "Web" with the redirect `http://localhost:8765/callback` for the check. The API's own redirect is `<CALBRIDGE_API_URL>/v1/connect/microsoft/callback`.
3. Add the delegated Microsoft Graph permissions `offline_access`, `User.Read` and `Calendars.ReadWrite`. A tenant may need an administrator to approve them, and for an existing registration to approve them again.
4. Create a client secret and set `CALBRIDGE_MICROSOFT_CLIENT_ID`, `CALBRIDGE_MICROSOFT_CLIENT_SECRET` and, to limit the sign-in to one tenant, `CALBRIDGE_MICROSOFT_TENANT` (default `common`).
5. Run the check. It prints an address, you sign in, and it prints the account, whether the grant can write, the calendars and the counts of a full pass and of a second pass with the delta link. It prints no event content and stores nothing.

```sh
go run ./cmd/server connector-check microsoft --calendar <id>
```

The flags `--port` and `--calendar` are in the [reference of the commands](docs/04.reference/2.commands.md#connector-check).

### Sign in with Keycloak

Create a confidential OpenID Connect client with the authorization code flow and PKCE (S256). Register `https://app.example.org/auth/v1/oidc/oidc/callback` on the app origin and use RS256. Set `CALBRIDGE_APP_URL`, `CALBRIDGE_API_URL`, `CALBRIDGE_OIDC_ISSUER` (for example `https://login.example.org/realms/team`), `CALBRIDGE_OIDC_CLIENT_ID` and `CALBRIDGE_OIDC_CLIENT_SECRET_FILE`. The file holds the client secret. Set `CALBRIDGE_OIDC_ICON=keycloak` for the logo. The button shows `CALBRIDGE_OIDC_NAME` or the issuer host without the port.

The API needs HTTPS access to discovery, the token endpoint and signing keys at their final addresses. The browser needs the authorization endpoint. Use the exact issuer, including any trailing slash. The ID token must include the invited address and `email_verified` set to the boolean `true`. Run `calbridge-server invite create --email user@example.org` and open the link. Connect Microsoft 365 and iCloud separately on the calendars page.

Keep the issuer and client registration stable through the move to accounts-go. A different client can get a different subject. Before changing either, have everyone link another usable sign-in method under **Your account**.

For local tests the Google stub also serves discovery and accepts the OpenID Connect callback. To use it behind a trusted local HTTPS proxy, set `OIDC_STUB_ISSUER` to that public address and use the same issuer in the API. The default Compose setup keeps the HTTP Google stub.

### Register the Google app

1. In the Google Cloud console, create an OAuth client of type "Web application".
2. Register `<CALBRIDGE_APP_URL>/auth/v1/oidc/google/callback`.
3. Use the scopes `openid email profile`.
4. Set `CALBRIDGE_GOOGLE_CLIENT_ID` and `CALBRIDGE_GOOGLE_CLIENT_SECRET`. Set both the app and API URLs.
5. Open an invitation and confirm the address by email. Enter your email and password directly or choose a provider. The provider sends you back through `/auth/v1/oidc/{provider}/callback`. The app continues automatically at `/account/return` in the same tab. Complete a second factor if asked.

Serve `/auth` and `/v1` on the app origin for the host-only session and CSRF cookies. Follow the [account upgrade procedure](docs/05.operations/3.database-and-migrations.md#move-existing-accounts) before replacing an older installation.

### Register the Google calendar app and check the connector

1. In the Google Cloud console, create a project and enable the Google Calendar API.
2. Set up the OAuth consent screen. Add the scopes `openid`, `email`, `https://www.googleapis.com/auth/calendar.readonly` and `https://www.googleapis.com/auth/calendar.events.owned`. Calbridge writes only the copies it made, and `calendar.events.owned` reaches only calendars the person owns, so a calendar shared with the role writer cannot be a target. Adding a scope to a published consent screen may need a new verification by Google.
3. Create an OAuth client of the type "Web application". It can be the client of the sign-in or another one, but the settings are separate, so a server that only signs in needs no encryption keys. Add the redirects `http://localhost:8765/callback` for the check and `<CALBRIDGE_API_URL>/v1/connect/google/callback` for the API.
4. Set `CALBRIDGE_GOOGLE_CALENDAR_CLIENT_ID` and `CALBRIDGE_GOOGLE_CALENDAR_CLIENT_SECRET`. A connector also needs the encryption keys below.
5. Run the check. It prints an address, you sign in, and it prints the account, whether the grant can write, the calendars and the counts of a full pass and of a second pass with the sync token. It prints no event content and stores nothing.

```sh
go run ./cmd/server connector-check google --calendar <id>
```

The flags `--port` and `--calendar` are in the [reference of the commands](docs/04.reference/2.commands.md#connector-check).

A grant connected before the connect flows asked for writing, or one where the person unticked writing, stays a reader. It reads and syncs but is never written to, and a pass that would write ends with `write_not_granted`. Connecting the same account again replaces the grant.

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
4. Check that the old key seals nothing, and then remove it. Run the query as the owner of the tables (the migration role): the role of the API sees one organization only, so it counts too few.

```sql
SELECT (SELECT count(*) FROM calendar_grants WHERE credential_key_id = 'old') AS credentials,
       (SELECT count(*) FROM calendar_sync_state WHERE sync_token_key_id = 'old') AS sync_tokens;
```

A grant that needs attention is not read, so its credential keeps the old key until the person connects again. A credential or a token whose key is missing does not open. The grant then shows `needs_attention` with the reason `credential_unreadable`, and a sync token that does not open is dropped, so the calendar gets a full pass. Losing every key means every person connects again.

### Register the Apple app

Sign in with Apple needs a paid Apple Developer account. Do this in the Apple Developer portal, under Certificates, Identifiers & Profiles. The values below are for `https://api.calbridge.de`: for another API host, use the host of `CALBRIDGE_API_URL`.

1. Add an App ID of type "App" with the description `calbridge` and the explicit bundle ID `de.calbridge.app`. Tick the capability "Sign in with Apple".
2. Add a Services ID with the description `calbridge sign-in` and the identifier `de.calbridge.signin`. This is `CALBRIDGE_APPLE_SERVICE_ID`. Open it, tick "Sign in with Apple" and choose Configure: the primary App ID is `de.calbridge.app`, the domain is `app.calbridge.de` and the return URL is `https://app.calbridge.de/auth/v1/oidc/apple/callback`. No file has to be uploaded to the server.
3. Add a key named `calbridge sign-in` with "Sign in with Apple" and the primary App ID `de.calbridge.app`. Download the `.p8` file, which Apple allows once. The Key ID is `CALBRIDGE_APPLE_KEY_ID`.
4. Copy the Team ID from the membership details. It is `CALBRIDGE_APPLE_TEAM_ID`.
5. Keep the key in OpenBao only: the KV v2 mount `calbridge.de/sign-in-keys`, path `apple`, key `private_key` with the full PEM text, custom metadata `owner=calbridge` and `rotation=manual`. Delete the downloaded file. The mount, its read policy and the delivery of the value as the file `/run/secrets/apple-sign-in-key` belong to the infrastructure repository.
6. Set `CALBRIDGE_APPLE_SERVICE_ID`, `CALBRIDGE_APPLE_TEAM_ID`, `CALBRIDGE_APPLE_KEY_ID` and `CALBRIDGE_APPLE_PRIVATE_KEY_FILE=/run/secrets/apple-sign-in-key`. All four or none. `CALBRIDGE_APP_URL` and `CALBRIDGE_API_URL` are required then. Without them the Apple routes answer `404`. Calbridge never writes the key to a log, an error or an answer. It must be a PKCS#8 key on P-256.
7. Allow form POST on the Apple callback. Restart the API before the generated client secret reaches 179 days.

For Hide My Email, invite the Apple relay address and configure delivery to the relay. Existing identities continue to use the verified issuer and subject.

## 📄 License

[Elastic License 2.0](LICENSE)

The legal texts of the imprint and the privacy page are not under this license. All rights are reserved for them, see [NOTICE](NOTICE).

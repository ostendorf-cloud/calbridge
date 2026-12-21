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

Base only, with the two public sites. This version holds:

- the Go API with health, readiness and metrics,
- the first migration with accounts, organizations and invitations,
- the invitation model and the operator command that creates, lists and revokes invitations,
- the landing page for `calbridge.de` and the documentation for `docs.calbridge.de`, both in English and German, each as a container image.

- the Microsoft 365 connector, which can read a calendar: sign-in with the authorization code flow and PKCE, token renewal, the calendar list and the changes of a calendar over the rolling window. `calbridge-server connector-check microsoft` checks it against a real tenant.
- the sign-in with Google (OpenID Connect with PKCE) that ends in a server-side session cookie. An invited person registers on the first sign-in.

Not there yet: Microsoft push notifications, writing events, the pages of the web app and the sync engine. The connector returns tokens and cursors as values, and a later step stores them. The decision records in [`decisions/`](decisions) fix the model the next steps build on.

## 🛠️ Development

You need [mise](https://mise.jdx.dev) and a container engine (Podman by default, `COMPOSE="docker compose"` for Docker).

```sh
mise install
task dev      # PostgreSQL and the migrations through Compose, the API on the host with reload
task up       # the built image through Compose
task check    # every check
```

The sites need Node and pnpm, which mise installs too. Run `task install:web` once, then:

```sh
task dev:landing   # the landing page with reload, http://127.0.0.1:3200/en-US
task dev:docs      # the documentation with reload, http://127.0.0.1:3100
```

`task up` builds both sites as images and serves them on the same ports. The pages of the documentation are in [`docs/`](docs).

The API listens on `http://localhost:8080`: `GET /healthz`, `GET /readyz` and, on port 9090, `GET /metrics`. The settings are in [`.env.example`](.env.example).

### Create an invitation

Invitations are links the operator hands over. Only the hash of the token is stored, and the link is printed once.

```sh
CALBRIDGE_DATABASE_URL=postgres://calbridge_api:... CALBRIDGE_APP_URL=http://localhost:3000 \
  go run ./cmd/server invite create --email anna@example.org --note "for Anna"
docker compose exec api /calbridge-server invite list
docker compose exec api /calbridge-server invite revoke <id>
```

The API and the migrations use two URLs and two roles. `CALBRIDGE_DATABASE_URL` is the URL of the role `calbridge_api`, which owns no table and has no `BYPASSRLS`, so the row-level security policies bind it. `CALBRIDGE_MIGRATION_DATABASE_URL` is the URL of the owner of the tables and only `migrate` reads it. The operator creates `calbridge_api` before the first migration. The migrations grant it its rights.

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

### Register the Google app

1. In the Google Cloud console, create an OAuth client of type "Web application".
2. Add the redirect `<CALBRIDGE_API_URL>/v1/auth/google/callback`.
3. Use the scopes `openid email profile`.
4. Set `CALBRIDGE_GOOGLE_CLIENT_ID` and `CALBRIDGE_GOOGLE_CLIENT_SECRET`. Both or neither. `CALBRIDGE_APP_URL` and `CALBRIDGE_API_URL` are required then. Without them the Google routes answer `404`.
5. Know the flow. An invited person opens `<CALBRIDGE_API_URL>/v1/auth/google/start?invitation=<token>`. A registered person uses the same link without `invitation`. The browser ends on `<CALBRIDGE_APP_URL>/`, or on `<CALBRIDGE_APP_URL>/sign-in?error=<code>` when the sign-in fails. The codes are `invitation_invalid`, `invitation_email_mismatch`, `email_in_use`, `not_registered` and `signin_failed`.

An address that an account owns already is never joined to a second identity at sign-in: the code is `email_in_use`. The session cookie `__Host-calbridge_session` needs HTTPS or `localhost`. A session ends after 30 days, or after 7 days without use.

## 📄 License

[Elastic License 2.0](LICENSE)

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

There is no sign-in, no web app and no calendar connector yet. The decision records in [`decisions/`](decisions) fix the model the next steps build on.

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
CALBRIDGE_DATABASE_URL=... CALBRIDGE_APP_URL=http://localhost:3000 \
  go run ./cmd/server invite create --email anna@example.org --note "for Anna"
docker compose exec api /calbridge-server invite list
docker compose exec api /calbridge-server invite revoke <id>
```

An invitation is valid for 14 days unless `--ttl` says otherwise (at most 90 days).

## 📄 License

[Elastic License 2.0](LICENSE)

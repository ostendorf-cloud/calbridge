# calbridge

Installs [calbridge](https://github.com/ostendorf-cloud/calbridge) on a Kubernetes cluster.

## Prerequisites

- Kubernetes 1.27 or newer.
- A PostgreSQL database reachable from the cluster, with `db/migrations` either already
  applied or applicable by this chart's own migration Job (see "Migrations" below).
- **The database role this chart connects as must be `NOSUPERUSER` and `NOBYPASSRLS`.**
  `db/migrations` enables `FORCE ROW LEVEL SECURITY` on every table that references `users`:
  that is the actual per-user isolation guarantee, not application code. `FORCE` binds the
  policy to the table's own owning role too, but a Postgres superuser, or any role carrying
  the `BYPASSRLS` attribute, is exempt from row level security regardless of `FORCE`. If the
  role named by `config.databaseUser` has either property, every row-level-security policy
  this application depends on provides no actual protection, silently. Provisioning that role
  correctly is the cluster operator's responsibility: this chart has no way to enforce it from
  here, and never creates the role itself.
- A `Secret` already in the target namespace, created by your own secret manager operator,
  carrying the required database password and encryption key (see "Secrets" below). This
  chart never creates that `Secret` itself.
- A Gateway API controller already installed in the cluster, if `httproute.enabled` is used
  instead of `ingress.enabled`. This chart never installs the Gateway API CRDs or a Gateway
  itself.

## Installing

From a checkout, fetch the `ostendorf-netpol` dependency first. See "NetworkPolicy" below.

```sh
helm dependency build charts/calbridge
helm install calbridge charts/calbridge \
  --set existingSecret.name=calbridge-secrets \
  --set config.databaseUrl=postgres://postgres.example.svc:5432/calbridge?sslmode=require \
  --set config.databaseUser=calbridge_app \
  --set migrationJob.databaseUser=calbridge_migrator
```

The chart has no usable default for `existingSecret.name`, `config.databaseUrl`,
`config.databaseUser` or `migrationJob.databaseUser`: the render fails an install or upgrade
that leaves any of them empty, with a message naming the missing key. The default values
otherwise install calbridge with neither an `Ingress` nor a Gateway API `HTTPRoute`: nothing
routes external traffic to it until one is enabled.

This chart is also published as an OCI artifact, versioned in lock-step with every release, once
a publish workflow for it exists; none does yet, so for now install or `helm pull` it by path
from a checkout of this repository, as above.

## Migrations run as a separate role

This chart's own migration Job (below) always authenticates as `migrationJob.databaseUser`, a
role distinct from `config.databaseUser` (the render fails otherwise, naming both), configured
alongside its own password key, `existingSecret.migrationDatabasePasswordKey` (falling back to
`existingSecret.databasePasswordKey` when left unset). This mirrors
`docker-compose.yaml`'s own two-role split: a bootstrap superuser used only to apply
`db/migrations`, and a separate, restricted role the application actually connects as, see that
file's own comment for the full reasoning.

The reason the two must differ: `migrationJob.databaseUser` runs `db/migrations` and therefore
OWNS every table this chart's schema creates. A correctly-provisioned `config.databaseUser`
(`NOSUPERUSER NOBYPASSRLS`) is still fully bound by `FORCE ROW LEVEL SECURITY` for every
ordinary application query, since ownership is irrelevant to `FORCE` and only a superuser or a
`BYPASSRLS` role bypasses it. But a role that both migrates and serves the application would,
precisely because it owns the tables, also be able to run
`ALTER TABLE ... NO FORCE ROW LEVEL SECURITY` or drop the policy outright: PostgreSQL's own
`ALTER TABLE` reference documents ownership, not `FORCE`, as what that command checks. Letting
the two collapse into one role would accept a weaker boundary than
`docker-compose.yaml`'s own two-role split: a compromised or buggy application process could
not just read another user's rows through a live connection, but could also switch the
protection off for every user at once, by virtue of owning the tables. This chart therefore
never renders with the two equal.

`config.databaseUser` needs its privileges granted by `migrationJob.databaseUser`, which owns
the tables. This chart cannot do that itself: it does not own the database and runs no step
after the migration Job that could, so provisioning them is the cluster operator's
responsibility. The list is not left to the operator to work out, though, because a privilege
granted here that is not granted elsewhere makes
`internal/storage/postgres`'s own row level security tests prove less than they claim. It is
exactly what `docker-compose.yaml`'s `grant-app-role` service applies, and
`internal/depsync`'s `TestTheApplicationRoleAndTheTestRoleHoldTheSameGrants` is what keeps the
three copies from drifting apart. It reads the block below as one of its three sources, with
`<config.databaseUser>` standing in for the role name, and compares the privileges each list
grants per object rather than the statement text, so reordering or rewrapping a statement here
is not drift and adding a privilege is:

```sql
GRANT USAGE ON SCHEMA public TO <config.databaseUser>;
GRANT SELECT, INSERT, UPDATE, DELETE ON users TO <config.databaseUser>;
GRANT SELECT, INSERT, DELETE ON identities, calendars, mcp_audit_log TO <config.databaseUser>;
GRANT SELECT, INSERT, UPDATE, DELETE ON connections, edges, event_mapping, api_tokens, calendar_grants TO <config.databaseUser>;
GRANT EXECUTE ON FUNCTION users_find_by_email(text) TO <config.databaseUser>;
GRANT EXECUTE ON FUNCTION identities_find_by_provider_subject(text, text) TO <config.databaseUser>;
GRANT EXECUTE ON FUNCTION grant_counterparties() TO <config.databaseUser>;
GRANT EXECUTE ON FUNCTION edge_owners() TO <config.databaseUser>;
GRANT EXECUTE ON FUNCTION edges_naming_calendar(uuid, uuid) TO <config.databaseUser>;
GRANT EXECUTE ON FUNCTION api_tokens_find_by_hash(bytea) TO <config.databaseUser>;
ALTER DEFAULT PRIVILEGES IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO <config.databaseUser>;
```

Three things about that list are deliberate rather than incidental:

- Each table gets exactly the privileges its own repository in `internal/storage/postgres`
  uses, and no more. `users` gets no `DELETE` because nothing deletes a user row other than
  account deletion, which does hold it. `calendar_grants` gets `UPDATE` for the MCP tool that
  changes a grant's level, the one column its update query sets. `calendars` and `identities`
  get no `UPDATE` because neither has an update query; for `calendars` that withheld privilege is
  a guarantee an integration test asserts directly, so granting it here without revisiting that
  test would weaken a check rather than widen a permission. `mcp_audit_log` gets no `UPDATE`
  either, and a trigger refuses one from any role, so the log is append-only for a role that
  holds the privilege by a default grant too.
- The six `EXECUTE` grants are the only way `config.databaseUser` reads a row it does not
  own, or counts one: a local account by email (also what resolves the address a grant names), a
  sign-in identity by `(provider, subject)`, the addresses on the other side of a grant, the ids
  of the users who own an edge, which the scheduled reconcile starts from, the number of
  edges that name one calendar, which a teardown asks before it removes a managed calendar,
  and the API token a request's hash names, which authenticates the MCP server before any user
  is known.
  Each function is revoked from `PUBLIC` in `db/migrations`, so these grants are what actually decide
  who may call them.
- `ALTER DEFAULT PRIVILEGES` covers a table a later migration adds, and only one added after it
  runs, by the role that ran it. It cannot retroactively cover the tables above, which is why
  each of them is still named explicitly. It is compared like every other statement here, and
  the integration test's own role carries the same rule: without that, the first table a
  migration adds would arrive with `UPDATE` in a deployment and without it in the test, and an
  assertion about what the role may not do would hold there for a reason no deployment has.

## Migrations

A pre-install,pre-upgrade Helm hook Job applies `db/migrations` with
[dbmate](https://github.com/amacneil/dbmate) before this chart's own Deployment is created or
updated, an upgrade included, so a new image's pods never start against an old schema. The
migration files themselves are embedded into the chart as a `ConfigMap`, through a
`charts/calbridge/migrations` symlink to the repository's own `db/migrations` (not a
hand-copied duplicate: `helm.Files.Glob` only ever reads inside a chart's own directory, so the
symlink is what keeps this chart's migrations always matching what `internal/storage` actually
needs). `dbmate up` is idempotent (it tracks what it already applied in its own
`schema_migrations` table), so re-running it on every upgrade against an already-migrated
database is safe.

Disable it with `migrationJob.enabled: false` for a deployment that applies `db/migrations`
some other way; see "Values" below.

The migration Job assembles its own connection URL from `config.databaseUrl`,
`migrationJob.databaseUser` (falling back to `config.databaseUser` when unset; see "One role,
or two" above) and the existing Secret's password with plain POSIX shell parameter expansion,
not a URL encoder: the password must therefore contain no character that needs
percent-encoding in a URL (no `@`, `/`, `:`, `%`, whitespace, ...). This organisation's own
secret-generation convention (`openssl rand -hex ...`, see `docker-compose.yaml`) already
produces hex-only passwords, which have none; generate the password the same way.

## Secrets

Every secret-shaped setting is read from one existing `Secret`, named by
`existingSecret.name`, key by key. This chart never offers a values-driven way to create its
own `Secret` from plaintext values: the `Secret` itself comes from your own secret manager
operator (External Secrets, Vault, SOPS, or similar), and this chart only ever references it
by name.

| Env var | `values.yaml` key | Default key in the Secret | Required |
| --- | --- | --- | --- |
| `DATABASE_PASSWORD` | `existingSecret.databasePasswordKey` | `DATABASE_PASSWORD` | Yes |
| `ENCRYPTION_KEY` | `existingSecret.encryptionKeyKey` | `ENCRYPTION_KEY` | Yes |

Neither key has a fallback: a `Secret` missing `databasePasswordKey` or `encryptionKeyKey`
fails the pod at the Kubernetes level (`CreateContainerConfigError`), not silently with an
empty value. `DATABASE_PASSWORD` must be free of characters that need percent-encoding in a
URL; see "Migrations" above. `ENCRYPTION_KEY` is hex encoded, exactly 32 bytes decoded
(`internal/config`'s own `encryptionKeyBytes`, matching `internal/storage/postgres`'s AES-256
key length), for example generated with `openssl rand -hex 32`: it encrypts
`connections.credentials` and `event_mapping.encrypted_details` at rest, per
`db/migrations`.

## Provider sign-in

`internal/auth` adds sign in through any OpenID Connect issuer. `config.auth.providers` is a list,
empty by default, which offers no provider sign-in. Each entry renders `OIDC_PROVIDERS` and the
`OIDC_<NAME>_*` variables, where `<NAME>` is the entry's `name` in upper case with dashes written
as underscores. The list order is the order of the sign-in buttons.

| Entry key | Env var | Notes |
| --- | --- | --- |
| `name` | in `OIDC_PROVIDERS` | Required. Lower case letters and digits with single dashes, starting with a letter, at most 32 characters. `callback` is reserved. |
| `issuer` | `OIDC_<NAME>_ISSUER` | Required. It has no default. |
| `clientId` | `OIDC_<NAME>_CLIENT_ID` | Required. |
| `label` | `OIDC_<NAME>_NAME` | Optional text of the sign-in button. |
| `redirectUrl` | `OIDC_<NAME>_REDIRECT_URL` | Optional. Empty builds it from the redirect base. |
| `clientSecretKey` | none | Optional key of the client secret in `existingSecret.name`. |

The well known issuers, for a first entry:

| Name | Issuer |
| --- | --- |
| `google` | `https://accounts.google.com` |
| `microsoft` | `https://login.microsoftonline.com/common/v2.0`, or a tenant specific issuer |
| `apple` | `https://appleid.apple.com` |

```yaml
config:
  appUrl: https://calbridge.example.com
  auth:
    providers:
      - name: google
        issuer: https://accounts.google.com
        clientId: 1234.apps.googleusercontent.com
        label: Google
```

The redirect URL of every entry without a `redirectUrl` is
`<redirect base>/login/<name>/callback`. The redirect base is `config.auth.redirectBaseUrl`
(`OIDC_REDIRECT_BASE_URL`), and `config.appUrl` when that is empty. The render fails for an entry
with neither. The URL must match the redirect URL registered for the application at that
provider's own console. A mismatch there is how the provider rejects the sign-in attempt, not a
failure this chart can catch at render time.

Each configured provider's client secret is read from the same existing `Secret` as
`DATABASE_PASSWORD` and `ENCRYPTION_KEY` above, key by key, exactly like those two. This chart
never offers a values-driven way to set a client secret, so none ever appears in `values.yaml`,
a `ConfigMap` or in `helm template` and `helm install --set` output. The default key is
`OIDC_<NAME>_CLIENT_SECRET`, for example `OIDC_GOOGLE_CLIENT_SECRET`. `clientSecretKey` names
another key.

`existingSecret.name` is required on every install regardless, since `DATABASE_PASSWORD` and
`ENCRYPTION_KEY` are read from it too, so a configured provider always has a Secret to read its
client secret from.

Two entries may not name one issuer. A stored identity is keyed by the provider name, so one
issuer under two names would split a person into two accounts. An entry named `apple` asks for
the `openid` scope only. Every other name asks for `openid`, `profile` and `email`.

### What address a provider account gets

calbridge uses a provider's email claim as the account's address only when the ID token marks
that claim verified. Otherwise the account gets a placeholder under `sign-in.calbridge.invalid`,
derived from the provider's subject, which is a name that can never resolve (RFC 2606).

For the providers named `microsoft` and `apple` that is every account, not an exception. Any
other name needs a verified email claim, or the sign-in gets no account:

| Provider | Address the account gets |
| --- | --- |
| Google | the verified email claim |
| Microsoft | always a placeholder: Entra ID emits no `email_verified` claim in either token version, and Microsoft's own ID token claims reference says to never use `email` for authorization or to save data for a user |
| Apple | always a placeholder: calbridge never requests the email scope, since that would move Apple's callback to a POST |

That placeholder is the address `GET /api/v1/me` returns and the UI shows, and nothing in this
release can change it. Believing an unverified claim instead would let a tenant administrator
name somebody else's address, so this is a deliberate trade and not an oversight. If your users
need to see their real address, Google sign-in and local accounts are the two paths that give
them one today; letting a person confirm and correct their own address is tracked separately.

Apple sign-in grants identity and nothing else: a person who signs in with Apple gets an
account, and no calendar is connected. An iCloud calendar is connected separately over CalDAV
with an Apple ID and an app-specific password, because Apple has no calendar API equivalent to
Google Calendar or Microsoft Graph.

Apple's client secret is not a fixed string like the other two. It is an ES256 JWT the operator
mints from a key downloaded once from the Apple Developer portal, and Apple refuses one whose
`exp` is more than six months out. Nothing in this chart or in calbridge can renew it, and
nothing warns before it lapses: Apple sign-in simply starts failing. Treat the Secret key it
lives under as something with an expiry date, re-mint it on a schedule, and roll the Secret
before the old one runs out. Google and Microsoft client secrets have their own expiry policies
set per application at those providers, which is worth checking when the credential is created.

## Google Calendar connection

A person connects a Google Calendar account through `POST /api/v1/connections/google/start`. It
uses its own OAuth client, separate from the Google sign-in client above: sign-in asks for
identity, the connection asks for calendar access, and the two have different consent screens.

- `config.googleCalendar.clientId` sets `GOOGLE_CALENDAR_CLIENT_ID`. Empty means no Google
  connection is offered.
- The client secret is read from the existing `Secret` under
  `existingSecret.googleCalendarClientSecretKey`, default `GOOGLE_CALENDAR_CLIENT_SECRET`.
- `config.appUrl` is required once the client id is set. Register
  `<APP_URL>/api/v1/connections/google/callback` as an authorised redirect URI at Google.
  A mismatch is how Google rejects the connection, not a failure this chart catches at render
  time.

## Microsoft 365 calendar connection

A person connects a Microsoft 365 calendar through `POST /api/v1/connections/microsoft/start`.
It uses its own app registration, separate from the Microsoft sign-in client above: sign-in asks
for identity, the connection asks for calendar access.

- `config.microsoftCalendar.clientId` sets `MICROSOFT_CALENDAR_CLIENT_ID`. Empty means no
  Microsoft connection is offered.
- The client secret is read from the existing `Secret` under
  `existingSecret.microsoftCalendarClientSecretKey`, default `MICROSOFT_CALENDAR_CLIENT_SECRET`.
- `config.microsoftCalendar.tenant` sets `MICROSOFT_CALENDAR_TENANT`. It is a tenant id, a
  verified domain, or one of `organizations`, `common` and `consumers`. Empty uses the service's
  own default. It is rendered only once the client id is set.
- `config.appUrl` is required once the client id is set. Register
  `<APP_URL>/api/v1/connections/microsoft/callback` as a web redirect URI on the app
  registration. A mismatch is how Microsoft rejects the connection, not a failure this chart
  catches at render time.
- The connection asks for the delegated permissions `Calendars.ReadWrite` and `offline_access`.
  Application permissions are not used.
- The refresh token is the stored credential. Microsoft replaces it on use, and the service
  writes each new one back, encrypted, before it uses it.
- Disconnecting deletes the stored credential. Microsoft has no call that ends a grant from the
  service's side, so the person removes the app's access in their Microsoft account to end it.

## Microsoft push notifications

Graph can tell the service that a calendar changed. It sends a request to
`POST /api/v1/hooks/microsoft`. A notification carries no change data. It only starts one more
full pass, like Google's.

- `config.webhook.baseUrl` turns the route on, together with `config.microsoftCalendar.clientId`.
  It is the same setting the Google route uses.
- Empty, the default, mounts no route and the scheduled reconcile alone keeps calendars current.
  Without `config.microsoftCalendar.clientId` the route is not mounted either.
- Graph validates the address when a subscription is created. The route answers that handshake.
- Each subscription carries its own random `clientState`, which is its authentication. The route
  sits outside the session and the CSRF check.
- Notifications are rate limited apart from the sign-in routes, per subscription and for the
  whole route. A request over either budget gets a `429` with `Retry-After`.
- An unknown subscription gets the same answer an accepted notification does.
- The `clientState` never appears in a response or a log line.
- Subscriptions are held in memory. After a restart they are opened again on the next pass.
  A notification lost in between is repaired by the scheduled reconcile.

## Closing registration

Registration is open by default. Until `config.registrationClosed` is `true`, an instance
reachable from the internet is open to anyone who can reach it:

- Anyone can create a local account through `POST /api/v1/auth/signup`.
- Anyone with an account at a configured provider can create one by signing in with it.

Both paths create an account on first use, so both sit behind one switch. Set
`config.registrationClosed` to `true` once the accounts that should exist do.

- A closed instance answers both paths with `403` and the code `permission_denied`.
- No account is created.
- An account that already exists keeps signing in, by password or by provider.
- The login screen stops offering signup.

A closed instance has no invite flow, so a new person can only be added by opening it again
for as long as it takes them to sign up.

## Google push notifications

Google can tell the service that a calendar changed instead of waiting for the next scheduled
reconcile. It sends a request to `POST /api/v1/hooks/google`. A notification carries no change data.
It only starts one more full pass, which reads every calendar the way the schedule does.

- `config.webhook.baseUrl` turns the route on, together with `config.googleCalendar.clientId`.
  It is the public HTTPS base URL, for example `https://calbridge.example.com`, and the service
  appends the route to it.
- Empty, the default, mounts no route and the scheduled reconcile alone keeps calendars current.
  Without `config.googleCalendar.clientId` the route is not mounted either, whatever the base URL.
- Google delivers over HTTPS only. The service refuses another scheme, a path, a query and
  credentials at start.
- It is not `config.appUrl`. A sign-in setup may run over plain HTTP, where push cannot.
- The ingress or route must reach the service from the internet. The route sits outside the
  session and the CSRF check, because Google sends neither. The channel's own random token is its
  authentication.
- Notifications are rate limited apart from the sign-in routes, per notification channel and for
  the whole route. A request over either budget gets a `429` with `Retry-After`.
- An unknown channel gets the same `204` an accepted notification does.
- The token never appears in a response or a log line.

Opening, renewing and stopping channels belongs to the Google connection, not to this setting.

## Why `config.databaseUrl` is plain here

`config.databaseUrl` is a plain value, not read from `existingSecret`, because
`internal/config.Config`'s own `DatabaseURL` field is documented as "the connection URL without
credentials: scheme, host, port, database name and query parameters only" — `config.databaseUser`
and the secret-only `DATABASE_PASSWORD` are assembled into a real connection separately
(`internal/storage/postgres.NewPoolWithCredentials`), not carried in the URL itself.

## Exposing the service

Enable at most one of `ingress.enabled` and `httproute.enabled`. The render fails with a
readable message when both are enabled, rather than installing two routes that disagree about
who owns traffic for this release:

```sh
# Ingress
helm install calbridge charts/calbridge \
  --set ingress.enabled=true \
  --set ingress.className=nginx \
  --set ingress.hosts[0].host=calbridge.example.com \
  --set ingress.hosts[0].paths[0].path=/ \
  --set ingress.hosts[0].paths[0].pathType=Prefix

# Gateway API HTTPRoute
helm install calbridge charts/calbridge \
  --set httproute.enabled=true \
  --set httproute.parentRefs[0].name=my-gateway \
  --set httproute.parentRefs[0].namespace=gateway-system \
  --set httproute.hostnames[0]=calbridge.example.com
```

`httproute.parentRefs` must name at least one Gateway; the render fails otherwise, rather than
installing an `HTTPRoute` that nothing ever attaches.

## Metrics and probes live on their own port

`cmd/calbridge` runs two listeners, through govue's `httpserver.RunMetrics`: the public one,
`config.listenAddr`/`service.port`, and a second, metrics one,
`config.metricsListenAddr`/`service.metricsPort`, serving liveness, readiness and metrics. Each
workload has two Services. The main `Service` carries the `http` port only. A second one, named
`<fullname>-metrics`, carries the `metrics` port only. It is always `ClusterIP` and not
configurable. `templates/ingress.yaml` and `templates/httproute.yaml` both route only to
`service.port`, never to `service.metricsPort`, so a caller reaching this application through
either still cannot scrape its metrics or poll its probes that way.

`config.listenAddr` must encode the same port as `service.port`, and `config.metricsListenAddr` the
same port as `service.metricsPort`: the render fails with a readable message otherwise, rather than
installing a Deployment whose probes and Service point at a port `cmd/calbridge` never listens
on.

The readiness probe's `periodSeconds` and `failureThreshold` set how long the Service and the
route keep sending new connections to a pod that has started shutting down; `config.drainDelay`
must stay above their product, so govue's graceful shutdown has already failed that probe for a
full period before it closes the listener. `terminationGracePeriodSeconds` in turn stays above
`config.drainDelay` plus however long an in-flight request may take to finish, so the kubelet
never kills the container before that shutdown sequence gets to finish on its own. The three
defaults already satisfy both orderings; changing one means checking the other two.

## The rate limits are per client only with trusted proxies configured

`cmd/calbridge` rate limits two sets of routes by the client address its
limiters resolve, through govue's `clientip` package: the ones a request
reaches with no session (`POST /api/v1/auth/signup`,
`POST /api/v1/auth/login` and the two provider sign-in routes) and
`POST /api/v1/grants`, which answers whether an account exists for an
address. The two have separate budgets, so sharing calendars cannot use
up what a login needs. `config.trustedProxyCIDRs` is empty by default.
With nothing configured, the resolver trusts no proxy and keys every
request on its TCP peer.

`templates/ingress.yaml` and `templates/httproute.yaml` both route every
request through the chosen `Ingress` controller or Gateway data plane
before it reaches this Service, so with `config.trustedProxyCIDRs` left
empty, the TCP peer calbridge sees is that controller or data plane for
every request alike, not the client. Each budget then ends up shared by
every client instead of kept one per client, and one client exhausting
one trips that limit for everyone else too.

Three rules keep the setting safe:

- The render fails when `config.trustedProxyCIDRs` is empty while `ingress.enabled` or
  `httproute.enabled` is true. The same holds for `mcp.config.trustedProxyCIDRs` and the MCP
  server's own route. Without a route an empty value stays valid.
- `values.schema.json` refuses a range with the prefix length 0, `0.0.0.0/0` and `::/0`. A
  trusted range of every address lets any sender name the client address it likes through
  `X-Forwarded-For`, which defeats the limiter. The schema does so for both values.
- The value lists the ingress controller's or Gateway data plane's pods. It does not list the
  whole pod range. Any pod inside a listed range can send an `X-Forwarded-For` header that the
  resolver trusts, so a range as wide as the pod network trusts every workload in the cluster.

Set `config.trustedProxyCIDRs` to the address or CIDR range the ingress
controller's or Gateway data plane's pods send traffic from, as a comma
separated list, so the resolver trusts the `X-Forwarded-For` entry that
component appends and recovers the real client address instead. A single
pod address is a valid entry, written as `10.42.1.10/32`, and so is a
range such as `10.0.0.0/8`. Prefer the narrowest range the controller's
pods are guaranteed to stay inside. The right value depends on the ingress
controller or Gateway implementation in the cluster; consult its own
documentation for the pod network or source address its data plane uses to
reach a Service, and verify the resolved address changes per client rather
than staying fixed before relying on it.

The NetworkPolicy below makes the same claim from the network side: only the
controller's pods may reach the public port at all.

## ServiceMonitor

The chart can render one `ServiceMonitor` per workload for the Prometheus Operator. It is off by
default, because the `ServiceMonitor` CRD must exist in the cluster. The shape is the metrics
contract of the `ostendorf-netpol` library chart.

| ServiceMonitor | Selects | Renders |
| --- | --- | --- |
| `templates/servicemonitor.yaml` | The application's Service | While `metrics.serviceMonitor.enabled` |
| `templates/landing-servicemonitor.yaml` | The landing server's Service | While `metrics.serviceMonitor.enabled` |
| `templates/mcp-servicemonitor.yaml` | The MCP server's Service | While `metrics.serviceMonitor.enabled` and `mcp.enabled` |

- Each monitor selects its workload's metrics Service by the selector labels plus
  `app.kubernetes.io/component: metrics`, which the main Service does not carry. It has one
  endpoint: the Service port named `metrics`, the path `/metrics`.
- All three workloads serve `/metrics` on their metrics port. The monitors carry no namespace, so
  Helm installs them into the release namespace.
- `metrics.serviceMonitor.interval` is a Prometheus duration such as `30s`. Empty leaves the
  field out, so the scrape interval of the Prometheus applies.
- `metrics.serviceMonitor.labels` come on top of the chart's labels on every monitor. A key that
  matches a chart label replaces it. Set the label your Prometheus selects monitors by, for
  example `release: prometheus`.

The scraper must also pass the `NetworkPolicy`. While `metrics.serviceMonitor.enabled` is `true`,
each workload's policy gets one more ingress rule: its metrics port (`service.metricsPort`,
`landing.service.metricsPort`, `mcp.service.metricsPort`) from the peers in `networkPolicy.scraper.from`,
`landing.networkPolicy.scraper.from` or `mcp.networkPolicy.scraper.from`. The rule comes from
`ostendorf-netpol.scraperRule`, which fails the render on an empty peer list. With the switch off,
no rule renders, so a default install is unchanged. The default peer, every pod of the namespace
`monitoring`, is not verified against a running collector: name your Prometheus there. A list in
an override replaces the default.

## NetworkPolicy

Each workload renders one `NetworkPolicy`, on by default, from the `ostendorf-netpol` library
chart. The chart lists it under `dependencies` in `Chart.yaml`, so run `helm dependency build
charts/calbridge` before a render or an install from a checkout. The policy needs a CNI that
enforces `NetworkPolicy`. Without one the objects render and do nothing.

| Policy | Selects | Egress by default |
| --- | --- | --- |
| `templates/networkpolicy.yaml` | The application's pods and the migration Job's pods | DNS, Postgres, HTTPS to the internet |
| `templates/landing-networkpolicy.yaml` | The landing server's pods | DNS |
| `templates/mcp-networkpolicy.yaml` | The MCP server's pods, only while `mcp.enabled` | DNS, Postgres |

Ingress:

- Each policy admits the workload's public port, `service.port`, `landing.service.port` or
  `mcp.service.port`, from the pods named in that workload's `networkPolicy.ingressController.from`
  and from nobody else.
- The render fails when a workload's policy and its route are both on and `from` is empty,
  since the default deny would drop every request the controller sends. Set `from` to the
  controller's pods or turn that workload's `networkPolicy.enabled` off.
- `from` takes the peers Kubernetes defines: `namespaceSelector`, `podSelector` or `ipBlock`.
  Put the namespace and the pod selector in one peer to require both.
- The metrics port gets a rule only while `metrics.serviceMonitor.enabled` is `true`: it admits the
  peers in `networkPolicy.scraper.from`. See "ServiceMonitor" above. The kubelet's liveness and
  readiness probes are not subject to a `NetworkPolicy` on the node that runs the pod.

Egress is a decision for the cluster owner, because it is where a default cannot know the
cluster. The defaults are:

- DNS first, to `networkPolicy.dns.to`, the cluster DNS pods in `kube-system`.
- The application and the MCP server reach Postgres on the port `config.databaseUrl` names, 5432
  when it names none. The MCP server shares the application's database settings, so it needs the
  same rule. `networkPolicy.database.to` is empty by default, which opens that port to every
  destination. Narrow it to the database pods or the database address.
- The application reaches HTTPS, port 443, anywhere on the internet except the private ranges.
  Google, Microsoft, the OIDC providers and the CalDAV hosts users add all sit there.
  `networkPolicy.internet.to` lists the allowed destinations and excludes `10.0.0.0/8`,
  `172.16.0.0/12`, `192.168.0.0/16`, `169.254.0.0/16`, `127.0.0.0/8` and the shared address
  space `100.64.0.0/10`, and for IPv6 `fc00::/7`, `fe80::/10` and `::1/128`. The NAT64 prefix
  `64:ff9b::/96` is not excluded, so a cluster that reaches IPv4 hosts through NAT64 keeps
  working. Set `networkPolicy.internet.enabled` to `false` to drop the rule.
- The landing server needs DNS only.

Anything else goes in `extraEgress` and `extraIngress` of that workload. The migration Job
carries the application's name and instance labels, so the application's policy covers it. It
reaches Postgres and DNS through the same rules. It runs as a pre-install and pre-upgrade hook:
on the first install no policy exists yet, and on an upgrade the policy of the previous release
still applies.

The Google and Microsoft push routes have a third, separate budget each, kept per
notification channel or subscription and for the whole route rather than per client address.
See "Google push notifications" and "Microsoft push notifications" above.

## The public landing server

This chart renders two workloads, not one: the application
(`templates/deployment.yaml` and friends) and, alongside it, the public landing
server on `templates/landing-deployment.yaml`, `templates/landing-service.yaml`,
`templates/landing-serviceaccount.yaml`, `templates/landing-ingress.yaml` and
`templates/landing-httproute.yaml`. It is a separate static build
(`cmd/calbridge-landing`, see `internal/landingapi` and `internal/landingconfig`)
with its own container image, its own `Deployment` and its own route, so a
correction to the privacy policy's text is a new image for this workload alone,
never a redeployment of the application.

Both workloads always render; only each one's route is optional, and each one's
`ingress.enabled`/`httproute.enabled` pair is independent of the other's.
`landing.ingress.enabled` and `landing.httproute.enabled` are mutually
exclusive, exactly like the application's own pair above, and neither is
enabled by default.

`landing.config.appUrl` is the application's own public base URL, for example
`https://app.calbridge.example.com`. `internal/landingapi` renders it into
every page the landing server serves in place of its own placeholder, so the
same built image serves any deployment's own application host; it has no
usable default and the render fails without it, the same shape
`config.databaseUrl` and `existingSecret.name` already take above.

`landing.config.operator` is the real-world operator the imprint, the privacy
statement and the terms name. The chart renders it as the `OPERATOR_*`
environment variables `internal/landingconfig` reads. The values are not
secret, so they sit in the pod spec and not in a Secret. The repository holds
no operator data and the chart has no default for it.

- `name`, `street`, `postalCode`, `city` and `email` are required. The landing
  server refuses to start without them, and the render fails first.
- `country`, `phone`, `representative`, `register`, `vatId`,
  `contentResponsible` and `dataProtection` are optional. An empty value renders
  no variable, and its line stays out of the pages.
- Every field is a string of at most 300 characters. Set `postalCode` with
  `--set-string` or quote it in a values file. `--set` reads `01067` as the
  number 1067, and the schema rejects a number.
- The landing server also rejects a placeholder such as `[Postal address]` or
  `TODO`, a control character and an email address without an `@` and a dot in
  the domain part.

```sh
helm install calbridge charts/calbridge \
  --set landing.config.operator.name="Example Operator" \
  --set landing.config.operator.street="Example Street 1" \
  --set-string landing.config.operator.postalCode=01067 \
  --set landing.config.operator.city="Example City" \
  --set landing.config.operator.email=legal@calbridge.example.com
```

`landing.config.listenAddr` must encode the same port as `landing.service.port`,
and `landing.config.metricsListenAddr` the same port as `landing.service.metricsPort`,
for the same reason the application's own "Metrics and probes live on their own
port" section gives; the render fails with a readable message otherwise.

```sh
# Ingress
helm install calbridge charts/calbridge \
  --set landing.ingress.enabled=true \
  --set landing.ingress.className=nginx \
  --set landing.ingress.hosts[0].host=calbridge.example.com \
  --set landing.ingress.hosts[0].paths[0].path=/ \
  --set landing.ingress.hosts[0].paths[0].pathType=Prefix

# Gateway API HTTPRoute
helm install calbridge charts/calbridge \
  --set landing.httproute.enabled=true \
  --set landing.httproute.parentRefs[0].name=my-gateway \
  --set landing.httproute.parentRefs[0].namespace=gateway-system \
  --set landing.httproute.hostnames[0]=calbridge.example.com
```

The landing server carries no session, no CSRF protector and no database
connection at all: see `internal/landingapi`'s own package doc for why.

The link runs the other way too: `config.publicSiteUrl`, the landing page's
own base URL, for example `https://calbridge.example.com`. `internal/httpapi`
renders it into the application's login screen and signed-in shell as the
"back to the public site" link. Empty by default, which renders no such
link, the correct shape for a deployment that has not published a landing
page, or installs the application standalone (`landing.config.appUrl` and
`config.publicSiteUrl` are two independent, unrelated settings: setting one
does not imply or require the other).

## The MCP server

`mcp.enabled` adds a third workload, off by default: `cmd/calbridge-mcp`, the Model Context
Protocol server for the calendar graph. See `docs/calbridge-mcp.md`. It renders
`templates/mcp-deployment.yaml`, `templates/mcp-service.yaml`,
`templates/mcp-serviceaccount.yaml`, `templates/mcp-ingress.yaml` and
`templates/mcp-httproute.yaml`, and nothing at all while `mcp.enabled` is false.

- It signs a client in with an API token, minted on the application's token page.
- It shares the application's database settings and Secret: `config.databaseUrl`,
  `config.databaseUser` and `existingSecret` feed both. It connects as the same
  `NOSUPERUSER` and `NOBYPASSRLS` role, so row level security protects it as it does the
  application. It also holds `ENCRYPTION_KEY`, because the store decrypts a credential at its
  boundary, even though no tool reads one.
- `mcp.ingress.enabled` and `mcp.httproute.enabled` are mutually exclusive and off by default,
  exactly like the application's own pair. The endpoint is `POST /mcp`.
- `mcp.config.listenAddr` and `mcp.config.metricsListenAddr` must encode the same ports as
  `mcp.service.port` and `mcp.service.metricsPort`. The render fails otherwise.
- `mcp.config.trustedProxyCIDRs` works like `config.trustedProxyCIDRs`. The failed token attempt
  limit keys on the resolved client address. The render fails when it is empty while
  `mcp.ingress.enabled` or `mcp.httproute.enabled` is true, and the schema refuses a prefix
  length 0.
- `mcp.networkPolicy` works like the application's, with DNS and Postgres egress. The render
  fails when a route is on and `mcp.networkPolicy.ingressController.from` is empty. See
  "NetworkPolicy" above.
- `mcp.config.authFailRateLimitBurst` and `mcp.config.authFailRateLimitPer` set that limit. A
  valid token spends nothing.
- `mcp.config.grantRateLimitBurst` and `mcp.config.grantRateLimitPer` limit the grant tools,
  `create_grant` and `update_grant`, like the web route for a grant is limited. The budget is
  per user. The defaults are the application's own, `10` per `1m`. A burst of `0` refuses every
  grant change.
- `mcp.config.allowedOrigins` lists browser origins that may call the endpoint. A request with
  no `Origin` header is always allowed. A request with one is refused with a 403 unless it is
  listed. The default lists none.
- The application's token page shows the endpoint a client connects to. The chart hands it the
  application as `MCP_PUBLIC_URL`, `https://<host>/mcp` from the first `mcp.ingress.hosts` entry
  or the first `mcp.httproute.hostnames` entry. A wildcard host is skipped for the next one.
  `config.mcpPublicUrl` overrides it, for an endpoint reached another way. Its path must be
  `/mcp`, and its host may not be a wildcard. With neither, the page hides its MCP
  section.

```sh
helm install calbridge charts/calbridge \
  --set mcp.enabled=true \
  --set mcp.httproute.enabled=true \
  --set mcp.httproute.parentRefs[0].name=my-gateway \
  --set mcp.httproute.parentRefs[0].namespace=gateway-system \
  --set mcp.httproute.hostnames[0]=mcp.calbridge.example.com
```

## Database

This chart ships with no Postgres subchart: the database is a connection this chart takes as
configuration (`config.databaseUrl`, `config.databaseUser`, `existingSecret`), reachable from
the cluster, not a dependency this chart installs or manages itself. See "Migrations run as a
separate role", "Migrations" and "Secrets" above for what it requires, and `internal/config`
for the full list `cmd/calbridge` reads today.

## Values

| Key | Description | Default |
| --- | --- | --- |
| `replicaCount` | Number of pod replicas. | `1` |
| `image.repository` | Container image repository. | `ghcr.io/ostendorf-cloud/calbridge` |
| `image.tag` | Image tag. Defaults to the chart's `appVersion`. | `""` |
| `image.pullPolicy` | Image pull policy. | `IfNotPresent` |
| `serviceAccount.create` | Create a ServiceAccount for the Deployment. | `true` |
| `podLabels` | Extra labels on the pod template. Must not set `app.kubernetes.io/name` or `app.kubernetes.io/instance`; the render fails otherwise, since either would collide with this chart's own immutable selector label. | `{}` |
| `service.type` | Kubernetes Service type. | `ClusterIP` |
| `service.port` | Service and public container port. Keep in sync with `config.listenAddr`. | `8080` |
| `service.metricsPort` | Metrics container port (liveness, readiness, metrics). Keep in sync with `config.metricsListenAddr`. Exposed on its own `<fullname>-metrics` Service, which is always `ClusterIP` and not configurable; the main Service carries the `http` port only, and the `Ingress` and the `HTTPRoute` never route to the metrics port. See "Metrics and probes live on their own port" above. | `8081` |
| `ingress.enabled` | Expose the service through an `Ingress`. | `false` |
| `httproute.enabled` | Expose the service through a Gateway API `HTTPRoute`. | `false` |
| `httproute.parentRefs` | Gateways this `HTTPRoute` attaches to. | `[{name: ""}]` |
| `httproute.hostnames` | Hostnames this `HTTPRoute` matches. | `[]` |
| `readinessProbe.periodSeconds` / `readinessProbe.failureThreshold` | Readiness probe timing. Their product is the drain window; see "Metrics and probes live on their own port" above. | `2` / `1` |
| `terminationGracePeriodSeconds` | How long Kubernetes waits before killing the container. Must stay above `config.drainDelay`. | `30` |
| `config.listenAddr` | `LISTEN_ADDR`. Keep in sync with `service.port`. | `:8080` |
| `config.metricsListenAddr` | `METRICS_LISTEN_ADDR`. Keep in sync with `service.metricsPort`. | `:8081` |
| `config.drainDelay` | `DRAIN_DELAY`, a Go duration. Must stay above `readinessProbe.periodSeconds` times `readinessProbe.failureThreshold`. | `5s` |
| `config.logLevel` | Structured log level. | `info` |
| `config.reconcileInterval` | `RECONCILE_INTERVAL`, how often the scheduled full sync pass runs. One whole number and one unit, `m`, `h` or `d`, from `1m` to `24h`, for example `30m`, `6h` or `1d`. Empty renders no variable and keeps the service default of ten minutes. The service also accepts seconds and compound values such as `1h30m`. The schema refuses those so it can check the bounds exactly. | `""` |
| `config.databaseUrl` | `DATABASE_URL`, without credentials. Required; no usable default. The role `config.databaseUser` names MUST be `NOSUPERUSER` and `NOBYPASSRLS`. | `""` |
| `config.databaseUser` | `DATABASE_USER`. Required; no usable default. See "Migrations run as a separate role" above. | `""` |
| `existingSecret.name` | Name of the existing Secret carrying every key below. Required; no usable default. | `""` |
| `existingSecret.databasePasswordKey` | Key for `DATABASE_PASSWORD` in that Secret. | `DATABASE_PASSWORD` |
| `existingSecret.encryptionKeyKey` | Key for `ENCRYPTION_KEY` in that Secret. | `ENCRYPTION_KEY` |
| `existingSecret.migrationDatabasePasswordKey` | Key for `migrationJob.databaseUser`'s password. Falls back to `databasePasswordKey` when empty. | `""` |
| `migrationJob.enabled` | Run `db/migrations` as a pre-install,pre-upgrade hook Job. See "Migrations" above. | `true` |
| `migrationJob.databaseUser` | A separate role that applies `db/migrations`, distinct from `config.databaseUser`. Required; no usable default. See "Migrations run as a separate role" above. | `""` |
| `migrationJob.image.repository` / `migrationJob.image.tag` / `migrationJob.image.digest` | The dbmate image the migration Job runs. | `ghcr.io/amacneil/dbmate` / `2.38.1` / pinned, see `values.yaml` |
| `config.trustedProxyCIDRs` | `TRUSTED_PROXY_CIDRS`, a comma separated list of CIDRs (or bare addresses) naming the ingress controller's or Gateway's pods, not the whole pod range. Required while `ingress.enabled` or `httproute.enabled` is true. The schema refuses a prefix length 0. See "The rate limits are per client only with trusted proxies configured" above. | `""` |
| `networkPolicy.enabled` | Render the application's `NetworkPolicy`. See "NetworkPolicy" above. | `true` |
| `networkPolicy.ingressController.from` | Peers allowed to reach `service.port`. Required while the policy and a route are on. | `[]` |
| `networkPolicy.scraper.from` | Peers allowed to reach the metrics port while `metrics.serviceMonitor.enabled`. Must not be empty then. The `landing.` and `mcp.` policies have the same key. | every pod of the namespace `monitoring` |
| `networkPolicy.dns.to` | Destinations of the DNS rule. | cluster DNS pods in `kube-system` |
| `networkPolicy.database.to` | Destinations of the Postgres rule. Empty opens the port to every destination. | `[]` |
| `networkPolicy.internet.enabled` / `networkPolicy.internet.to` | The HTTPS 443 rule and its destinations. The defaults exclude the private ranges. | `true` / every address except the private ranges |
| `networkPolicy.extraIngress` / `networkPolicy.extraEgress` | Rules appended after the chart's own. | `[]` / `[]` |
| `metrics.serviceMonitor.enabled` | Render a `ServiceMonitor` for the application, the landing server and, while `mcp.enabled`, the MCP server. Needs the Prometheus Operator CRD. See "ServiceMonitor" above. | `false` |
| `metrics.serviceMonitor.interval` | Scrape interval as a Prometheus duration, for example `30s`. Empty leaves the field out. | `""` |
| `metrics.serviceMonitor.labels` | Extra labels on every `ServiceMonitor`, for example the label a Prometheus selects monitors by. | `{}` |
| `config.appUrl` | `APP_URL`, the public base URL the calendar connectors' redirect URLs are built from, and the fallback redirect base for sign-in. See "Provider sign-in" above. | `""` |
| `config.publicSiteUrl` | `PUBLIC_SITE_URL`, the public landing page's own base URL. Rendered into the login screen and the signed-in shell as the link back to the public site. Empty renders no such link. See "The public landing server" above. | `""` |
| `config.mcpPublicUrl` | `MCP_PUBLIC_URL`, the MCP endpoint the token page shows a client. Its path must be `/mcp`. Empty derives `https://<host>/mcp` from the first MCP route host while `mcp.enabled`. See "The MCP server" above. | `""` |
| `config.registrationClosed` | `REGISTRATION_CLOSED`. `true` refuses every new account, by password signup and by first provider sign-in. Existing accounts keep signing in. See "Closing registration" above. | `false` |
| `config.webhook.baseUrl` | `WEBHOOK_BASE_URL`, the public HTTPS base URL Google and Microsoft deliver push notifications to. No path, query or credentials. Empty mounts no webhook route. See "Google push notifications" and "Microsoft push notifications" above. | `""` |
| `config.webhook.google.rateLimitBurst` / `config.webhook.google.rateLimitPer` | `GOOGLE_WEBHOOK_RATE_LIMIT_BURST` and `GOOGLE_WEBHOOK_RATE_LIMIT_PER`, the per channel bucket of the push route. A burst of 1 to 100000 and a Go duration of one second to one hour. | `30` / `1m` |
| `config.webhook.google.globalRateLimitBurst` / `config.webhook.google.globalRateLimitPer` | `GOOGLE_WEBHOOK_GLOBAL_RATE_LIMIT_BURST` and `GOOGLE_WEBHOOK_GLOBAL_RATE_LIMIT_PER`, the bucket for the whole push route. A burst of 1 to 1000000 and the same duration range. | `300` / `1m` |
| `config.webhook.microsoft.rateLimitBurst` / `config.webhook.microsoft.rateLimitPer` | `MICROSOFT_WEBHOOK_RATE_LIMIT_BURST` and `MICROSOFT_WEBHOOK_RATE_LIMIT_PER`, the per subscription bucket of the Microsoft push route. A burst of 1 to 100000 and a Go duration of one second to one hour. | `30` / `1m` |
| `config.webhook.microsoft.globalRateLimitBurst` / `config.webhook.microsoft.globalRateLimitPer` | `MICROSOFT_WEBHOOK_GLOBAL_RATE_LIMIT_BURST` and `MICROSOFT_WEBHOOK_GLOBAL_RATE_LIMIT_PER`, the bucket for the whole Microsoft push route. A burst of 1 to 1000000 and the same duration range. | `300` / `1m` |
| `config.googleCalendar.clientId` | `GOOGLE_CALENDAR_CLIENT_ID`, the Google Calendar connection's OAuth client. Empty means no Google connection. See "Google Calendar connection" above. | `""` |
| `config.microsoftCalendar.clientId` / `config.microsoftCalendar.tenant` | `MICROSOFT_CALENDAR_CLIENT_ID` and `MICROSOFT_CALENDAR_TENANT`, the Microsoft 365 calendar connection's app registration and tenant. Empty client id means no Microsoft connection. See "Microsoft 365 calendar connection" above. | `""` / `""` |
| `existingSecret.googleCalendarClientSecretKey` / `existingSecret.microsoftCalendarClientSecretKey` | Keys for the two calendar connections' client secrets in that Secret. | `GOOGLE_CALENDAR_CLIENT_SECRET` / `MICROSOFT_CALENDAR_CLIENT_SECRET` |
| `landing.config.appUrl` | `APP_URL`, the application's own public base URL the landing server links every call to action at. Required; no usable default. See "The public landing server" above. | `""` |
| `landing.config.operator.name` / `.street` / `.postalCode` / `.city` / `.email` | `OPERATOR_NAME`, `OPERATOR_STREET`, `OPERATOR_POSTAL_CODE`, `OPERATOR_CITY` and `OPERATOR_EMAIL`, the operator the imprint, privacy statement and terms name. Required; no usable default. See "The public landing server" above. | `""` |
| `landing.config.operator.country` / `.phone` / `.representative` / `.register` / `.vatId` / `.contentResponsible` / `.dataProtection` | `OPERATOR_COUNTRY`, `OPERATOR_PHONE`, `OPERATOR_REPRESENTATIVE`, `OPERATOR_REGISTER`, `OPERATOR_VAT_ID`, `OPERATOR_CONTENT_RESPONSIBLE` and `OPERATOR_DATA_PROTECTION`. Optional. Empty renders no variable and leaves the line out of the pages. | `""` |
| `mcp.enabled` | Renders the MCP server's Deployment, Service and ServiceAccount. See "The MCP server" above. | `false` |
| `mcp.ingress.enabled` / `mcp.httproute.enabled` | The MCP server's own route. Mutually exclusive. | `false` |
| `mcp.config.trustedProxyCIDRs` | `TRUSTED_PROXY_CIDRS` of the MCP server. Required while `mcp.ingress.enabled` or `mcp.httproute.enabled` is true. The schema refuses a prefix length 0. | `""` |
| `mcp.networkPolicy.enabled` / `.ingressController.from` / `.dns.to` / `.database.to` / `.extraIngress` / `.extraEgress` | The MCP server's policy, with the same meaning as the application's keys. | `true` / `[]` / cluster DNS pods / `[]` / `[]` / `[]` |
| `landing.networkPolicy.enabled` / `.ingressController.from` / `.dns.to` / `.extraIngress` / `.extraEgress` | The landing server's policy. Egress is DNS only. | `true` / `[]` / cluster DNS pods / `[]` / `[]` |
| `mcp.config.authFailRateLimitBurst` / `mcp.config.authFailRateLimitPer` | `AUTH_FAIL_RATE_LIMIT_BURST` and `AUTH_FAIL_RATE_LIMIT_PER`, the failed bearer attempts one client address may make and the interval that refills one. | `10` / `"1m"` |
| `mcp.config.grantRateLimitBurst` / `mcp.config.grantRateLimitPer` | `GRANT_RATE_LIMIT_BURST` and `GRANT_RATE_LIMIT_PER`, the grant changes one user may make through the tools and the interval that refills one. | `10` / `"1m"` |
| `mcp.config.allowedOrigins` | `ALLOWED_ORIGINS`, comma separated browser origins allowed to call the endpoint. A request with no `Origin` header is always allowed. | `""` |
| `config.auth.providers` | The sign-in providers, rendered as `OIDC_PROVIDERS` and the `OIDC_<NAME>_*` variables. Each client secret key defaults to `OIDC_<NAME>_CLIENT_SECRET` in the existing Secret. See "Provider sign-in" above. | `[]` |
| `config.auth.redirectBaseUrl` | `OIDC_REDIRECT_BASE_URL`. Empty falls back to `config.appUrl`. | `""` |

See `values.yaml` for the full list, including resources, startup and liveness probes, and pod
security settings.

## Upgrading

A plain `helm upgrade` is safe for any change to this chart's values: there is no persistent
state in the chart itself and no migration step runs today. No release has shipped a breaking
change to a value's name or shape yet; one that does will be noted here with the version it
changed in.

## Uninstalling

```sh
helm uninstall calbridge
```

Removes every object this chart created. Nothing is left behind: this chart holds no persistent
volume and no `Secret` of its own.

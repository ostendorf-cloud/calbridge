# charts/calbridge

`charts/calbridge/` is the Helm chart for the real deployment. It has no Postgres subchart, the
shape `charts/solobill` uses.

- It renders two workloads, and a third on request.
- The application: `templates/deployment.yaml` and friends.
- The public landing server, under the `landing` values key: `templates/landing-deployment.yaml`
  and friends.
- The MCP server, under the `mcp` values key: `templates/mcp-deployment.yaml` and friends.
  It is off until `mcp.enabled`, and it reuses the application's database settings and Secret.
- Each workload exposes its own service through either an `Ingress` or a Gateway API
  `HTTPRoute`, chosen in values.
- Neither is enabled by default on any workload.
- Each pair is independent of the other's.

## NetworkPolicy and the dependency

- Each workload has its own policy: `templates/networkpolicy.yaml`,
  `templates/landing-networkpolicy.yaml` and `templates/mcp-networkpolicy.yaml`. They call the
  `ostendorf-netpol` library chart, which `Chart.yaml` lists under `dependencies`.
- The application's policy also covers the migration Job, which carries the same selector labels.
- `charts/calbridge/charts/` and `Chart.lock` are gitignored. Nothing is vendored.
- `task helm:deps` runs `helm dependency build`. `lint:helm`, `validate:kubeconform` and
  `test:helm` depend on it, so each needs the network to reach ghcr.io.
- `templates/validations.yaml` fails the render for an empty trusted proxy or an empty
  `networkPolicy.ingressController.from` behind a route. A route test suite that lists
  `validations.yaml` under `templates:` needs both set, or the guards fail it.

## ServiceMonitor

- Each workload has its own `ServiceMonitor` template, copied from the `ostendorf-netpol` metrics
  contract: `servicemonitor.yaml`, `landing-servicemonitor.yaml` and `mcp-servicemonitor.yaml`.
- One switch, `metrics.serviceMonitor.enabled`, covers all three. The MCP one also needs `mcp.enabled`.
- Each workload has a second Service, `<fullname>-metrics`, in `templates/metrics-service.yaml`,
  `landing-metrics-service.yaml` and `mcp-metrics-service.yaml`. It carries only the `metrics`
  port, is always `ClusterIP` and has the label `app.kubernetes.io/component: metrics`.
- The main Services carry the `http` port only and never that label. Each ServiceMonitor selects
  on the label, so it never matches the main Service.
- While the switch is on, each workload's policy admits the metrics port from its
  `networkPolicy.scraper.from`, through `ostendorf-netpol.scraperRule`. The rule renders only
  then, so a default install admits nothing. An empty `from` fails the render.

## Sign-in providers

- `config.auth.providers` is a list. Each entry renders `OIDC_PROVIDERS` and the
  `OIDC_<NAME>_*` variables, with the name in upper case and dashes as underscores, as govue's
  `oidc.EnvPrefix` does. `internal/config/AGENTS.md` describes what the service reads.
- A client secret only comes from `existingSecret.name`, key `OIDC_<NAME>_CLIENT_SECRET` or the
  entry's `clientSecretKey`. It never sits in values or a `ConfigMap`.
- The issuer has no default. The well known ones live in the `values.yaml` comment and the README.
- `config.appUrl` renders `APP_URL`. `config.auth.redirectBaseUrl` renders `OIDC_REDIRECT_BASE_URL`
  and falls back to it. `templates/validations.yaml` fails an entry that has neither it nor a
  `redirectUrl`.

## Validation

- `scripts/validate-chart.sh` renders the chart for its default values and every documented
  non-default combination, application and landing server alike.
- `task lint:helm` and `task validate:kubeconform` share it, so CI and a local run check the
  exact same combinations.
- A new values combination goes into that script.
- `internal/depsync` fails if the chart's memory limit and the Argon2id concurrency cap in
  `internal/auth` stop agreeing.

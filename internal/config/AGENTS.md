# internal/config

`internal/config` loads calbridge's configuration from the environment once, at startup, through
govue's `envconf`.

- The database connection, the encryption key and each sign-in provider's client secret follow
  `envconf`'s `SecretOrFile` and `RequiredSecretOrFile` `_FILE` suffix convention.
- The rest is server, logging, session, rate limit and provider sign-in configuration.
- `RECONCILE_INTERVAL` is how often the scheduled full reconcile runs. The default is ten
  minutes, the minimum one minute and the maximum 24 hours.
- The rate limit budgets are described in `internal/httpapi/AGENTS.md`.

## Sign-in providers

- govue's `oidc.LoadConfigs` reads them. `OIDC_PROVIDERS` lists the names in button order.
- Each name reads `OIDC_<NAME>_ISSUER`, `_CLIENT_ID`, `_CLIENT_SECRET` (or `_FILE`), and
  optionally `_REDIRECT_URL` and `_NAME`, the button label.
- Without `_REDIRECT_URL` the redirect is `OIDC_REDIRECT_BASE_URL` plus `/login/<name>/callback`.
- No issuer has a default here. The chart's values carry the well known ones.
- The scopes are fixed, never configured. `apple` asks for `openid` only, every other name for
  `oidc.DefaultScopes`.
- Two providers naming one issuer are refused. A stored identity is keyed by provider name, so
  one issuer under two names would split a person into two accounts.
- The `AUTH_*` sign-in variables are gone. Nothing reads them.

## Calendar connectors

- `APP_URL` is the public base URL the connectors' OAuth redirects are derived from. It is not
  read for sign-in.
- `GOOGLE_CALENDAR_CLIENT_ID` and `GOOGLE_CALENDAR_CLIENT_SECRET` (or `_FILE`) are the calendar
  connector's own OAuth client. They are separate from any sign-in client. A half-set pair is an
  error. A configured client needs a valid `APP_URL`, and the redirect URL is derived from it.
- `MICROSOFT_CALENDAR_CLIENT_ID` and `MICROSOFT_CALENDAR_CLIENT_SECRET` (or `_FILE`) are the
  Microsoft Graph connector's own OAuth client. They are separate from any sign-in client.
  - `MICROSOFT_CALENDAR_TENANT` is optional. Empty selects `organizations`. A value must be a
    tenant id, a verified domain, or `organizations`, `common` or `consumers`.
  - A half-set pair, or a tenant with no client, is an error.
  - A configured client needs a valid `APP_URL`. The redirect URL is derived from it, so no
    variable names it.

## Push and limits

- `WEBHOOK_BASE_URL` is the public HTTPS base URL Google and Microsoft Graph deliver push
  notifications to. It is
  empty by default, which leaves push off.
  - It accepts `https://host` and nothing else: no other scheme, path, query or credentials. A
    trailing slash is trimmed.
  - It is not `APP_URL`. A local setup may run over plain HTTP, where push cannot.
  - An error names the variable and never echoes its value.
- `GOOGLE_WEBHOOK_RATE_LIMIT_BURST` and `_PER` size the push route's per channel bucket.
  `GOOGLE_WEBHOOK_GLOBAL_RATE_LIMIT_BURST` and `_PER` size the bucket for the whole route.
  They are separate from `RATE_LIMIT_*`, so tuning a login budget never touches push.
- `MICROSOFT_WEBHOOK_RATE_LIMIT_BURST`, `_PER`, `MICROSOFT_WEBHOOK_GLOBAL_RATE_LIMIT_BURST` and
  `_PER` do the same for the Graph route, with the same defaults and bounds. They are separate
  from the Google budgets.
- `MCP_PUBLIC_URL` is the endpoint the Tokens page shows to MCP clients. It is empty by default,
  which hides the MCP section. A value is an http or https URL with the path `/mcp`, no
  credentials, query or fragment. The chart derives it from the MCP route host.
- `REGISTRATION_CLOSED` is a boolean and defaults to false, so registration is open. See
  `internal/auth/AGENTS.md`.

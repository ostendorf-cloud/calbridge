# internal/config

`internal/config` loads calbridge's configuration from the environment once, at startup, through
govue's `envconf`.

- The database connection, the encryption key and each sign-in provider's client secret follow
  `envconf`'s `SecretOrFile` and `RequiredSecretOrFile` `_FILE` suffix convention.
- The rest is server, logging, session, rate limit and provider sign-in configuration.
- `RECONCILE_INTERVAL` is how often the scheduled full reconcile runs. The default is ten
  minutes, the minimum one minute and the maximum 24 hours.
- The rate limit budgets are described in `internal/httpapi/AGENTS.md`.
- `GOOGLE_CALENDAR_CLIENT_ID` and `GOOGLE_CALENDAR_CLIENT_SECRET` (or `_FILE`) are the calendar
  connector's own OAuth client. They are separate from the `AUTH_GOOGLE_*` sign-in client. A
  half-set pair is an error. A configured client needs a valid `AUTH_BASE_URL`, and the redirect
  URL is derived from it.
- `MICROSOFT_CALENDAR_CLIENT_ID` and `MICROSOFT_CALENDAR_CLIENT_SECRET` (or `_FILE`) are the
  Microsoft Graph connector's own OAuth client. They are separate from the `AUTH_MICROSOFT_*`
  sign-in client.
  - `MICROSOFT_CALENDAR_TENANT` is optional. Empty selects `organizations`. A value must be a
    tenant id, a verified domain, or `organizations`, `common` or `consumers`.
  - A half-set pair, or a tenant with no client, is an error.
  - A configured client needs a valid `AUTH_BASE_URL`. The redirect URL is derived from it, so no
    variable names it.
- `WEBHOOK_BASE_URL` is the public HTTPS base URL Google and Microsoft Graph deliver push
  notifications to. It is
  empty by default, which leaves push off.
  - It accepts `https://host` and nothing else: no other scheme, path, query or credentials. A
    trailing slash is trimmed.
  - It is not `AUTH_BASE_URL`. Sign-in setup may run over plain HTTP, where push cannot.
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

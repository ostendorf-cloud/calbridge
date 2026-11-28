# internal/config

`internal/config` loads calbridge's configuration from the environment once, at startup, through
govue's `envconf`.

- The database connection, the encryption key and each sign-in provider's client secret follow
  `envconf`'s `SecretOrFile` and `RequiredSecretOrFile` `_FILE` suffix convention.
- The rest is server, logging, session, rate limit and provider sign-in configuration.
- `RECONCILE_INTERVAL` is how often the scheduled full reconcile runs. The default is ten
  minutes, the minimum one minute and the maximum 24 hours.
- The two rate limit budgets are described in `internal/httpapi/AGENTS.md`.
- `GOOGLE_CALENDAR_CLIENT_ID` and `GOOGLE_CALENDAR_CLIENT_SECRET` (or `_FILE`) are the calendar
  connector's own OAuth client. They are separate from the `AUTH_GOOGLE_*` sign-in client. A
  half-set pair is an error. A configured client needs a valid `AUTH_BASE_URL`, and the redirect
  URL is derived from it.
- `REGISTRATION_CLOSED` is a boolean and defaults to false, so registration is open. See
  `internal/auth/AGENTS.md`.

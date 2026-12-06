# calbridge-mcp

`cmd/calbridge-mcp` is the MCP server. It is its own binary and its own deployment. The decision
is `docs/adr/0004-the-mcp-server-shares-the-graph-rules-and-starts-with-api-tokens.md`.

- It lets an agent read the sync topology and create or change edges and grants.
- It may not create, change or delete a provider connection. No tool names one.
- It calls the same authorisation rules as the web API. `internal/httpapi.Graph` is that one copy.
- It reads and writes through `internal/storage/postgres`. It makes no call to the web service.

## Transport

- `POST /mcp` takes one JSON-RPC message and answers with JSON.
- `GET /mcp` answers 405, because the server opens no event stream.
- The methods are `initialize`, `ping`, `tools/list` and `tools/call`. A notification gets 202.
- The server keeps no session.
- An error that comes from calbridge is a tool result with `isError` set. A protocol error is a
  JSON-RPC error.

## Authentication

- A client sends `Authorization: Bearer cbt_...`.
- A user mints a token on the tokens page of the web UI, or with `POST /api/v1/tokens`.
- The tokens page shows the endpoint from `MCP_PUBLIC_URL`, whose path must be `/mcp`. Without
  it the page shows no MCP section. The chart derives it from the MCP route host.
- The secret is shown once. The database holds its SHA-256 hash.
- A token has a name, a scope, an expiry and a revocation time. An expiry is required and at most
  one year away. The page offers 7, 30, 90 or 365 days.
- A user holds at most 10 live tokens. The next mint gets 409.
- An unknown, expired, revoked or malformed token gets the identical 401.
- The scope `read` allows the read tools. The scope `write` allows all tools.
- A request without a token never reaches a tool. Each failed attempt is rate limited per client
  address. `AUTH_FAIL_RATE_LIMIT_BURST` (default 10) and `AUTH_FAIL_RATE_LIMIT_PER` (default
  `1m`) set the limit. A request over it gets 429 with `Retry-After`. A valid token spends
  nothing.

## Origin

- A request with no `Origin` header is allowed. An MCP client is not a browser and sends none.
- A request with an `Origin` header must match an entry of `ALLOWED_ORIGINS`. Otherwise it gets
  403 before authentication.
- `ALLOWED_ORIGINS` is a comma separated list of `scheme://host[:port]`. The default is empty, so
  no browser origin is allowed.
- The match is exact and case insensitive. An entry with a path or a wildcard is refused at
  startup, and so is the value `null`.
- The rule follows the transport text of the MCP specification, version 2025-06-18. A request
  with no Origin header passes, a request with an Origin that is not listed gets 403 before
  authentication.

## Tools

- `list_topology` returns accounts, calendars, edges, grants and detail levels.
- `list_connections` returns the connected accounts. It carries no credential.
- `list_calendars`, `list_edges` and `list_grants` return one part of the topology.
- `create_edge` draws an edge between two existing calendars.
- `update_edge` changes the detail level of an edge.
- `create_grant` shares one calendar with another account.
- `update_grant` changes the maximum detail level of a grant the caller owns. A grantee cannot
  change a grant.
- A narrower grant is enforced when the web service's next scheduled pass checks its grants. That
  pass tears down an edge above the new level. It does not lower the edge. The MCP process makes
  no provider call.
- `create_grant` and `update_grant` are rate limited like the web route for a grant. The budget
  is per user. `GRANT_RATE_LIMIT_BURST` (default 10) and
  `GRANT_RATE_LIMIT_PER` (default `1m`) set it. A call over it is a tool failure with the code
  `too_many_requests`. A burst of 0 refuses every grant change.
- No tool deletes. No tool reads an event.

## Refusals

- A calendar, edge or grant that does not exist and one the caller may not see give the same
  result, down to the text.
- A request over the limit of a grant gives `permission_denied`.
- The refusal text comes from `internal/httpapi`, so the web API and the MCP server cannot drift.

## Audit

- Every successful `create_edge`, `update_edge`, `create_grant` and `update_grant` writes a row to
  `mcp_audit_log`.
- The row holds the user, the token, the action, the subject and the time.
- The row is written in the transaction of the change. If the row fails, the change rolls back.
- A trigger refuses every update to the table, from any role. Only the deletion of the whole
  account removes rows.
- The application role keeps `DELETE` on the table for that account deletion. A compromised MCP
  process could delete audit rows of its own user. ADR 0004 records this consequence.
- The row never holds the token secret or its hash.

## Deployment

- The Helm chart renders the server under the `mcp` values key. It is off until `mcp.enabled`.
- It reads the application's `DATABASE_*` settings and `ENCRYPTION_KEY` from the same Secret.
- The application role needs `UPDATE` on `calendar_grants` for `update_grant`. A cluster that
  already runs the application grants it by hand. See the chart README.
- No workflow publishes the image yet. `Dockerfile.mcp` builds it.

## Not yet

- OAuth against local accounts for a client that speaks the MCP authorisation flow.
- A tool that deletes an edge or a grant.
- A tool that creates a target calendar.
- An audit log the application role cannot delete from.
- A tool that reports sync state. The refused-credential record lives in the memory of the web
  service, which the MCP process cannot read.

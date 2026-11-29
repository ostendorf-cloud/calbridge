# 4. The MCP server shares the graph rules and starts with API tokens

- Status: accepted
- Date: 2026-11-28
- Concept: `docs/concepts/calbridge.md`
- Related: `docs/adr/0002-a-revoked-grant-deletes-the-edge.md`

## Context

- Issue #14 asks for an MCP server that creates and changes edges and grants under the rules a
  person gets.
- `internal/httpapi/graph.go` holds those rules. Three of them matter: every read runs inside
  `Store.WithUser`, a missing row and a foreign row get the identical refusal, and
  `internal/sync` alone decides what a detail level means.
- The server is its own binary and its own deployment, so it cannot share a process with the web
  service.
- A leaked token or a compromised agent must not reach a provider credential.
- The owner decided on 2026-11-28 that the first pull request ships API tokens only, and that
  OAuth against local accounts follows separately.

## Decision

- `cmd/calbridge-mcp` imports the rules from `internal/httpapi` and the store from
  `internal/storage/postgres`. It makes no HTTP call to the web service and holds no second copy.
- The rules are exported from `internal/httpapi` as `Graph`, and the web handlers call the same
  `Graph`. A rule changes in one place.
- The transport is streamable HTTP, answered with JSON. The server keeps no session and opens no
  event stream.
- A client authenticates with a bearer API token. The user mints it on a signed-in page.
- The token is shown once, stored as a SHA-256 hash, carries an expiry, a scope and a name, and
  is revoked by a timestamp.
- The scope is `read` or `write`. Only `write` reaches the tools that create or change.
- The write tools are `create_edge`, `update_edge`, `create_grant` and `update_grant`. The grant
  change tool lowers or raises the maximum detail level of a grant the caller owns.
- The two grant tools are rate limited like the web route for a grant. The budget is per user.
- A request with an `Origin` header is refused unless the operator listed it. A request with no
  `Origin` header is allowed.
- Every edge or grant an agent creates or changes writes a row to an append-only audit log in the
  same transaction. The row names the token.
- The tool set has no tool that touches a provider connection, and no tool that reads event
  content.
- A tool that would call a provider is not in this version. An edge names an existing target
  calendar. The process holds no connector and no credential.

## Consequences

- An agent cannot ask calbridge to create a target calendar. A person does that in the UI.
- A new edge from the MCP server waits for the next scheduled reconcile. The process runs no
  engine, so it cannot queue a pass.
- The mirror lock does nothing in the MCP process. It lives in the web service's memory and
  `internal/mcp/mirror.go` takes none. An edge created there can meet a teardown of the same
  managed calendar in the web service. The foreign keys still refuse a calendar delete while an
  edge names it.
- A narrower grant is enforced at the web service's next scheduled pass, which checks every
  grant. That pass tears down an edge above the new level, it does not lower the edge. The MCP
  process makes no provider call, so it cannot enforce the change at once.
- The application role needs `UPDATE` on `calendar_grants` for the grant change tool. It held
  none before. A cluster that already runs the application adds the grant by hand.
- The rules package grows an exported surface. A change to it is a change to two entry points.
- The MCP server needs the database credentials of the application role. A compromised process
  reaches the same rows the web service does, bounded by row level security.
- The MCP server needs the encryption key to build the store, although no tool decrypts anything.
- The application role keeps `DELETE` on `mcp_audit_log`. A trigger refuses every `UPDATE`, but
  deleting an account removes its rows, so the privilege stays. A compromised MCP process could
  therefore delete audit rows of its own user. An append-only log needs a separate account
  deletion path and is left for a later change.
- A leaked token works until it expires or the user revokes it. The scope and the expiry bound
  the damage, and the audit log names what it did.
- OAuth is not there yet. A client that cannot send a bearer token cannot connect.

## Alternatives

- Call the web API over HTTP from the MCP server: needs a service credential or a forwarded
  session, and the cookie and CSRF contract does not fit a bearer token.
- Reimplement the rules in the MCP binary: two answers to one question, which the graph rules
  exist to prevent.
- Add the MCP routes to the web service: the issue asks for a separate deployment, and a token
  route on the public listener widens it.
- Use an MCP SDK: its API is still moving, the offline module cache holds only an old release,
  and this server needs four methods over a stateless POST.
- Store the token in clear: a database read would then give a working token.
- Store a salted slow hash: the token is 256 random bits, so a slow hash adds cost on every
  request and no protection.
- Ship OAuth in the same pull request: the owner split it out, and it needs an authorisation
  server of its own.

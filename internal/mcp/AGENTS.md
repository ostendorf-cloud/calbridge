# internal/mcp

`internal/mcp` is the MCP server over HTTP. See `docs/calbridge-mcp.md` and ADR 0004.

- `server.go` is a hand-written, minimal streamable HTTP server. `POST /mcp` takes one JSON-RPC
  message and answers JSON. Any other method gets 405. There is no session and no SSE stream.
  A notification gets 202. A batch is refused.
- It supports `initialize`, `ping`, `tools/list` and `tools/call`.
- `tools.go` lists the tools. Nine exist: five reads, `create_edge`, `update_edge`,
  `create_grant` and `update_grant`.
  - A read tool goes through `httpapi.Graph.Topology`. It shows what the web canvas shows.
  - A write tool calls `httpapi.Graph` and passes an audit hook. The hook runs in the change's
    transaction, so a failed audit write rolls the change back.
  - `create_grant` and `update_grant` share one per user budget, checked after the scope check.
    A new grant tool carries the `limited` flag. A test fails without it.
  - A new tool needs a test for the refusal shape and a line in `docs/calbridge-mcp.md`.
- `origin.go` holds the `Origin` rule. An absent header passes. A present one must be on the
  allow list, or the answer is 403 before authentication.
- No tool deletes, reads an event, connects an account or returns a credential. A test pins the
  tool list.
- The rules are not copied. A graph rule changes in `internal/httpapi/graph.go`, once, for both
  surfaces.

## What `internal/httpapi` gives it

- `graph_service.go` is the exported `Graph`, the same rule bodies without a web session. The two
  entrances cannot give two answers.
  - Each change takes an `Audit` hook that runs inside the change's transaction. Its error
    rolls the change back.
  - `Refusal` turns an error into the status, code and message a caller may show. A server
    fault collapses to a generic 500. Only the `busy` answer keeps its code.
- `tokens.go` carries `GET` and `POST /api/v1/tokens` and `DELETE /api/v1/tokens/{id}`.
  - A mint answers the secret once with `Cache-Control: no-store`. A list never shows one.
  - A token of another account is refused as a token that does not exist.
  - A user holds at most 10 live tokens, the cap govue's MCP access concept sets. A lifetime
    is 1 to 365 days.

## Authentication

- A bearer token `cbt_...` is hashed with SHA-256 and looked up by hash. See `internal/apitoken`.
- A missing, malformed, unknown, expired or revoked token gets one identical 401. Do not add a
  reason to it.
- Every failed attempt spends the budget of the client address. An empty budget gives 429.
  A valid token spends nothing.
- A token of scope `read` does not list a write tool and cannot call one.

## Refusal shape

- A missing row and a row of another account give the same bytes. `httpapi.Refusal` builds the
  answer. A tool failure carries its status, code and message and nothing else.
- A 5xx cause goes to the log by tool name only. Never log an argument or a token.

## Tests

- `storagetest.Store` imitates row level security with one scope field. Tests that share it with a
  running server do not use `t.Parallel`.
- The Postgres side of the token and audit tables is tested in `internal/storage/postgres`
  behind `DATABASE_URL`.

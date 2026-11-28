# internal/mcp

`internal/mcp` is the MCP server over HTTP. See `docs/calbridge-mcp.md` and ADR 0003.

- `server.go` is a hand-written, minimal streamable HTTP server. `POST /mcp` takes one JSON-RPC
  message and answers JSON. Any other method gets 405. There is no session and no SSE stream.
  A notification gets 202. A batch is refused.
- It supports `initialize`, `ping`, `tools/list` and `tools/call`.
- `tools.go` lists the tools. Eight exist: five reads, `create_edge`, `update_edge` and
  `create_grant`.
  - A read tool goes through `httpapi.Graph.Topology`. It shows what the web canvas shows.
  - A write tool calls `httpapi.Graph` and passes an audit hook. The hook runs in the change's
    transaction, so a failed audit write rolls the change back.
  - A new tool needs a test for the refusal shape and a line in `docs/calbridge-mcp.md`.
- No tool deletes, reads an event, connects an account or returns a credential. A test pins the
  tool list.
- The rules are not copied. A graph rule changes in `internal/httpapi/graph.go`, once, for both
  surfaces.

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

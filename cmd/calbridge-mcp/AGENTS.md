# cmd/calbridge-mcp

`cmd/calbridge-mcp` is the MCP server, issue #14. The design is `docs/calbridge-mcp.md` and ADR 0004.

- `main.go` only wires. The protocol, the tools and the token check live in `internal/mcp`.
- It imports the graph rules from `internal/httpapi` and the store from `internal/storage`.
  There is no second copy of a rule and no HTTP hop to the main service.
- It holds no provider connector and runs no sync. A new edge is picked up by the main
  service's next reconcile.
- It serves the endpoint on `LISTEN_ADDR` and liveness, readiness and metrics on
  `METRICS_LISTEN_ADDR`, through govue's `httpserver`. govue's HTTP metrics wrap the mux.
- It embeds no frontend. `go build` needs no `dist/`, unlike `cmd/calbridge`.
- `Dockerfile.mcp` builds its own image. `task mcp:build` and `task mcp:build:image` run it.
- The process needs the database role of the application and `ENCRYPTION_KEY`. The store
  constructor takes the key. No tool returns a credential.

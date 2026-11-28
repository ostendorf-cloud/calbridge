# db

`db/migrations/` holds the dbmate migrations.

- Tables: users, identities, connections, calendars, edges, calendar grants, the event
  mapping table, API tokens and the MCP audit log.
- `mcp_audit_log` is append-only: a trigger refuses `UPDATE`. `DELETE` stays granted because
  account deletion removes a user's rows.
- Row level security policies keep one user's rows apart from another's.
- The application database role is `NOSUPERUSER NOBYPASSRLS`, so the policies bind it.
- `SECURITY DEFINER` lookups are revoked from `PUBLIC` here. The explicit grant to the
  application role decides who may call them. See `internal/storage/AGENTS.md`.
- `sqlc.yaml` points sqlc's schema at `db/migrations` itself, parsed statically with no
  database connection.
- So `task generate:check` runs with no network and no port binding.

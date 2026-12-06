# db

`db/migrations/` holds the dbmate migrations.

- Tables: users, identities, connections, calendars, edges, calendar grants, the event
  mapping table, API tokens and the MCP audit log.
- `mcp_audit_log` is append-only: a trigger refuses `UPDATE`. `DELETE` stays granted because
  account deletion removes a user's rows.
- `identities.provider` holds a configured provider name. Its CHECK is govue's
  `oidc.ValidName` rule, so the two change together.
- `identities.user_id` is the one `ON DELETE CASCADE`. Account deletion still removes the
  identities explicitly.
- A down migration that would drop rows fails instead. Removing them is an operator decision.
- Row level security policies keep one user's rows apart from another's.
- The application database role is `NOSUPERUSER NOBYPASSRLS`, so the policies bind it.
- `SECURITY DEFINER` lookups are revoked from `PUBLIC` here. The explicit grant to the
  application role decides who may call them. See `internal/storage/AGENTS.md`.
- `sqlc.yaml` points sqlc's schema at `db/migrations` itself, parsed statically with no
  database connection.
- So `task generate:check` runs with no network and no port binding.

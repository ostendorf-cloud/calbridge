// SPDX-License-Identifier: Elastic-2.0

package syncengine

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/db"
)

// PgConnections is the ConnectionSource over the connections table.
type PgConnections struct {
	Pool *pgxpool.Pool
}

var _ ConnectionSource = (*PgConnections)(nil)

// syncConnection calls the database function that looks a connection up before an organization
// is set. It returns IDs and settings only. The query is here and not in sqlc, which cannot read
// the composite type of the function.
const syncConnection = `SELECT id, organization_id, level, state, source_grant_id, source_provider,
	source_provider_calendar_id, target_grant_id, target_provider, target_provider_calendar_id
FROM sync_connection($1)`

// Connection returns the connection of the ID, or ErrConnectionNotFound.
func (c *PgConnections) Connection(ctx context.Context, id uuid.UUID) (Connection, error) {
	var (
		conn         Connection
		level, state string
	)
	err := db.InPgxTx(ctx, c.Pool, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, syncConnection, id).Scan(
			&conn.ID, &conn.OrganizationID, &level, &state,
			&conn.Source.GrantID, &conn.Source.Provider, &conn.Source.ID,
			&conn.Target.GrantID, &conn.Target.Provider, &conn.Target.ID)
	})
	if db.IsNoRows(err) {
		return Connection{}, ErrConnectionNotFound
	}
	if err != nil {
		return Connection{}, fmt.Errorf("read the connection: %w", err)
	}
	conn.Level, conn.State = Level(level), ConnectionState(state)
	return conn, nil
}

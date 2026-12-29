// SPDX-License-Identifier: Elastic-2.0

package syncengine

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/calbridge/internal/projection"
)

// PgConnections is the ConnectionSource over the connections table.
type PgConnections struct {
	Pool *pgxpool.Pool
}

var _ ConnectionSource = (*PgConnections)(nil)

// syncConnection calls the database function that looks a connection up before an organization
// is set. It returns IDs and settings only. The query is here and not in sqlc, which cannot read
// the composite type of the function.
const syncConnection = `SELECT id, organization_id, level, max_level, state, source_grant_id, source_provider,
	source_provider_calendar_id, target_grant_id, target_provider, target_provider_calendar_id, source_organization_id, share_id,source_gone,target_gone
FROM sync_endpoints($1)`

// maxRules is more than the contract lets a connection have.
const maxRules = 1000

// Connection returns the connection of the ID with its rules, or ErrConnectionNotFound.
func (c *PgConnections) Connection(ctx context.Context, id uuid.UUID) (Connection, error) {
	var conn Connection
	err := db.InPgxTx(ctx, c.Pool, func(tx pgx.Tx) error {
		var (
			level, state string
			maxLevel     *string
		)
		if err := tx.QueryRow(ctx, syncConnection, id).Scan(
			&conn.ID, &conn.OrganizationID, &level, &maxLevel, &state,
			&conn.Source.GrantID, &conn.Source.Provider, &conn.Source.ID,
			&conn.Target.GrantID, &conn.Target.Provider, &conn.Target.ID, &conn.SourceOrganizationID, &conn.ShareID, &conn.Source.Gone, &conn.Target.Gone); err != nil {
			return err
		}
		conn.Level, conn.State = Level(level), ConnectionState(state)
		if maxLevel != nil {
			conn.MaxLevel = Level(*maxLevel)
		}
		if conn.ShareID != nil {
			return nil
		}
		// The organization is known only now. The policies need it from here on.
		if err := db.SetOrganization(ctx, tx, conn.OrganizationID); err != nil {
			return err
		}
		return settings(ctx, sqlcgen.New(tx), &conn)
	})
	if db.IsNoRows(err) {
		return Connection{}, ErrConnectionNotFound
	}
	if err != nil {
		return Connection{}, fmt.Errorf("read the connection: %w", err)
	}
	return conn, nil
}

// settings reads the rules of the connection and whether its copies are kept.
func settings(ctx context.Context, q *sqlcgen.Queries, conn *Connection) error {
	keep, err := q.GetConnectionKeepCopies(ctx, sqlcgen.GetConnectionKeepCopiesParams{ID: conn.ID, OrganizationID: conn.OrganizationID})
	if err != nil {
		return err
	}
	conn.KeepCopies = keep
	rows, err := q.ListConnectionRules(ctx, sqlcgen.ListConnectionRulesParams{
		OrganizationID: conn.OrganizationID, ConnectionID: conn.ID, RowLimit: maxRules,
	})
	if err != nil {
		return err
	}
	for _, r := range rows {
		rule := projection.Rule{Action: projection.Action(r.Action)}
		if err := json.Unmarshal(r.Match, &rule.Match); err != nil {
			return fmt.Errorf("decode the rule: %w", err)
		}
		conn.Rules = append(conn.Rules, rule)
	}
	return nil
}

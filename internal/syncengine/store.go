// SPDX-License-Identifier: Elastic-2.0

package syncengine

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
)

// pageSize is how many copies one query returns.
const pageSize = 500

// PgStore is the Store over PostgreSQL. Each call runs in a transaction that sets the
// organization, so the row-level security policy binds it as well as the WHERE clause.
type PgStore struct {
	Pool *pgxpool.Pool
}

var _ Store = (*PgStore)(nil)

// List returns every copy of the connection, in the order of the key.
func (s *PgStore) List(ctx context.Context, organizationID, connectionID uuid.UUID) ([]Copy, error) {
	var out []Copy
	err := db.InOrgTx(ctx, s.Pool, organizationID, func(q *sqlcgen.Queries) error {
		after := ""
		for {
			rows, err := q.ListCopies(ctx, sqlcgen.ListCopiesParams{
				OrganizationID: organizationID, ConnectionID: connectionID, After: after, PageSize: pageSize,
			})
			if err != nil {
				return err
			}
			for _, r := range rows {
				out = append(out, fromRow(r))
			}
			if len(rows) < pageSize {
				return nil
			}
			after = rows[len(rows)-1].SourceInstanceKey
		}
	})
	if err != nil {
		return nil, fmt.Errorf("list copies: %w", err)
	}
	return out, nil
}

// Insert adds a copy in state synced with an empty target ID.
func (s *PgStore) Insert(ctx context.Context, c Copy, now time.Time) error {
	err := db.InOrgTx(ctx, s.Pool, c.OrganizationID, func(q *sqlcgen.Queries) error {
		return q.InsertCopy(ctx, sqlcgen.InsertCopyParams{
			ID: c.ID, OrganizationID: c.OrganizationID, ConnectionID: c.ConnectionID, SourceInstanceKey: c.Key, Now: now,
		})
	})
	if err != nil {
		return fmt.Errorf("insert copy: %w", err)
	}
	return nil
}

// SaveTarget sets the target event ID and the hash of a copy.
func (s *PgStore) SaveTarget(ctx context.Context, organizationID, id uuid.UUID, targetEventID string, hash []byte, now time.Time) error {
	err := db.InOrgTx(ctx, s.Pool, organizationID, func(q *sqlcgen.Queries) error {
		n, err := q.UpdateCopyTarget(ctx, sqlcgen.UpdateCopyTargetParams{
			ID: id, OrganizationID: organizationID, TargetEventID: targetEventID, ContentHash: hash, Now: now,
		})
		if err == nil && n == 0 {
			return ErrCopyNotFound
		}
		return err
	})
	if err != nil {
		return fmt.Errorf("save target: %w", err)
	}
	return nil
}

// SetState moves the copies of the connection in one of the states in from to the state to.
func (s *PgStore) SetState(ctx context.Context, organizationID, connectionID uuid.UUID, from []State, to State, now time.Time) (int64, error) {
	states := make([]string, len(from))
	for i, f := range from {
		states[i] = string(f)
	}
	var n int64
	err := db.InOrgTx(ctx, s.Pool, organizationID, func(q *sqlcgen.Queries) error {
		var err error
		n, err = q.SetConnectionCopiesState(ctx, sqlcgen.SetConnectionCopiesStateParams{
			OrganizationID: organizationID, ConnectionID: connectionID, FromStates: states, State: string(to), Now: now,
		})
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("set state: %w", err)
	}
	return n, nil
}

// ExpireToRemoving moves the copies that wait since before or longer to removing.
func (s *PgStore) ExpireToRemoving(ctx context.Context, organizationID, connectionID uuid.UUID, before, now time.Time) (int64, error) {
	var n int64
	err := db.InOrgTx(ctx, s.Pool, organizationID, func(q *sqlcgen.Queries) error {
		var err error
		n, err = q.SetExpiredCopiesRemoving(ctx, sqlcgen.SetExpiredCopiesRemovingParams{
			OrganizationID: organizationID, ConnectionID: connectionID, Before: before, Now: now,
		})
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("expire copies: %w", err)
	}
	return n, nil
}

// Delete removes the row of a copy. A row that is gone is not an error.
func (s *PgStore) Delete(ctx context.Context, organizationID, id uuid.UUID) error {
	err := db.InOrgTx(ctx, s.Pool, organizationID, func(q *sqlcgen.Queries) error {
		_, err := q.DeleteCopy(ctx, sqlcgen.DeleteCopyParams{ID: id, OrganizationID: organizationID})
		return err
	})
	if err != nil {
		return fmt.Errorf("delete copy: %w", err)
	}
	return nil
}

// ExpiredConnections returns the connections with copies that wait since before or longer.
func (s *PgStore) ExpiredConnections(ctx context.Context, before time.Time, limit int) ([]ConnectionRef, error) {
	var out []ConnectionRef
	err := db.InTx(ctx, s.Pool, func(q *sqlcgen.Queries) error {
		rows, err := q.ExpiredAttentionConnections(ctx, sqlcgen.ExpiredAttentionConnectionsParams{
			Before: before, PageSize: int32(min(limit, 1<<20)), //nolint:gosec // Bounded by min.
		})
		if err != nil {
			return err
		}
		for _, r := range rows {
			out = append(out, ConnectionRef{OrganizationID: r.OrganizationID, ConnectionID: r.ConnectionID})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("find expired copies: %w", err)
	}
	return out, nil
}

func fromRow(r sqlcgen.Copy) Copy {
	return Copy{
		ID: r.ID, OrganizationID: r.OrganizationID, ConnectionID: r.ConnectionID, Key: r.SourceInstanceKey,
		TargetEventID: r.TargetEventID, ContentHash: r.ContentHash, State: State(r.State),
		NeedsAttentionSince: r.NeedsAttentionSince,
	}
}

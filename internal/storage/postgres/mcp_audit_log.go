// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package postgres

import (
	"context"

	"github.com/ostendorf-cloud/calbridge/internal/storage"
	"github.com/ostendorf-cloud/calbridge/internal/storage/postgres/sqlcgen"
)

// mcpAuditRepository satisfies storage.MCPAuditRepository. Every method
// requires a context storage.UserScope.WithUser produced; see
// txFromContext. Record runs on the transaction of the change it
// describes, so a change whose row fails does not commit.
type mcpAuditRepository struct{}

// Record implements storage.MCPAuditRepository.
func (r *mcpAuditRepository) Record(ctx context.Context, entry storage.MCPAuditEntry) (storage.MCPAuditEntry, error) {
	tx, err := txFromContext(ctx)
	if err != nil {
		return storage.MCPAuditEntry{}, err
	}

	row, err := sqlcgen.New(tx).CreateMCPAuditEntry(ctx, sqlcgen.CreateMCPAuditEntryParams{
		UserID:    entry.UserID,
		TokenID:   entry.TokenID,
		Action:    string(entry.Action),
		SubjectID: entry.SubjectID,
	})
	if err != nil {
		return storage.MCPAuditEntry{}, mapWriteError(err)
	}

	return mcpAuditEntryFromRow(row), nil
}

// List implements storage.MCPAuditRepository.
func (r *mcpAuditRepository) List(ctx context.Context) ([]storage.MCPAuditEntry, error) {
	tx, err := txFromContext(ctx)
	if err != nil {
		return nil, err
	}

	rows, err := sqlcgen.New(tx).ListMCPAuditEntries(ctx)
	if err != nil {
		return nil, mapReadError(err)
	}

	entries := make([]storage.MCPAuditEntry, len(rows))
	for i, row := range rows {
		entries[i] = mcpAuditEntryFromRow(row)
	}

	return entries, nil
}

func mcpAuditEntryFromRow(row sqlcgen.McpAuditLog) storage.MCPAuditEntry {
	return storage.MCPAuditEntry{
		ID:        row.ID,
		UserID:    row.UserID,
		TokenID:   row.TokenID,
		Action:    storage.MCPAuditAction(row.Action),
		SubjectID: row.SubjectID,
		CreatedAt: timeFromTimestamptz(row.CreatedAt),
	}
}

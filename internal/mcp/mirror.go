// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package mcp

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/storage"
)

// errNoProvider is what a provider call answers in this process. No tool
// reaches one: the graph rules only call CreateCalendar and DeleteEdge for
// an edge into a calendar calbridge creates and for a delete, and the MCP
// server offers neither. The refusal is the backstop if that changes.
var errNoProvider = errors.New("mcp: this process makes no provider calls")

// mirror is the httpapi.Mirror of the MCP process. It holds no provider
// credentials in use and runs no sync. A new edge is picked up by the
// main service's scheduled reconcile, so EdgeCreated has nowhere to send
// it. The per user lock is a no-op: it serialises only the web handlers of
// one process, and the cross-process case is the ADR 0003 consequence.
type mirror struct{}

// CreateCalendar implements httpapi.Mirror. It always refuses.
func (mirror) CreateCalendar(context.Context, uuid.UUID, uuid.UUID, string) (string, error) {
	return "", errNoProvider
}

// DiscardCalendar implements httpapi.Mirror. Nothing was created to discard.
func (mirror) DiscardCalendar(context.Context, uuid.UUID, uuid.UUID, string) error { return nil }

// EdgeCreated implements httpapi.Mirror. The main service finds the edge on
// its next scheduled reconcile.
func (mirror) EdgeCreated(uuid.UUID, uuid.UUID) {}

// DeleteEdge implements httpapi.Mirror. It always refuses.
func (mirror) DeleteEdge(context.Context, uuid.UUID, uuid.UUID) error { return errNoProvider }

// Lock implements httpapi.Mirror with no lock.
func (mirror) Lock(context.Context, uuid.UUID) (func(), error) { return func() {}, nil }

// GrantRevoked implements httpapi.Mirror. No tool revokes a grant.
func (mirror) GrantRevoked(storage.CalendarGrant) {}

// CredentialRefused implements httpapi.Mirror. This process never talks to
// a provider, so it never saw a refusal.
func (mirror) CredentialRefused(uuid.UUID) bool { return false }

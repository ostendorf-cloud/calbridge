// SPDX-License-Identifier: Elastic-2.0

package syncengine

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/projection"
)

// State is the state of a copy (decision 0001).
type State string

// The states of a copy.
const (
	StateSynced         State = "synced"
	StateNeedsAttention State = "needs_attention"
	// StateRemoving is the queue of deletes: the copy is to go, and the next Pass, Sweep or End
	// tries again until the target event and the row are gone.
	StateRemoving State = "removing"
)

// Level is how much of an event a copy shows (decision 0001).
type Level string

// The levels of a connection.
const (
	LevelBusy    Level = "busy"
	LevelTitle   Level = "title"
	LevelDetails Level = "details"
)

// ConnectionState is the state of a connection (decision 0001).
type ConnectionState string

// The states of a connection.
const (
	ConnectionActive ConnectionState = "active"
	ConnectionPaused ConnectionState = "paused"
	ConnectionEnding ConnectionState = "ending"
)

// Calendar names a calendar at its provider and the grant that reaches it.
type Calendar struct {
	Gone    bool
	GrantID uuid.UUID
	// Provider is the name of the provider, for example google. It labels metrics only.
	Provider string
	// ID is the ID of the calendar at the provider.
	ID string
}

// Connection is what the engine needs of a connection.
type Connection struct {
	ID                   uuid.UUID
	OrganizationID       uuid.UUID
	Source, Target       Calendar
	SourceOrganizationID uuid.UUID
	ShareID              *uuid.UUID
	Level                Level
	// MaxLevel is the ceiling of the rules. Empty means Level.
	MaxLevel Level
	// Rules are in the order they are kept.
	Rules []projection.Rule
	State ConnectionState
	// KeepCopies is set for an ending connection whose copies stay in the target.
	KeepCopies bool
}

// projection is the part of the connection that decides a copy.
func (c Connection) projection() projection.Connection {
	if c.ShareID != nil {
		return projection.Connection{Level: projection.Level(c.Level)}
	}
	return projection.Connection{
		Level: projection.Level(c.Level), MaxLevel: projection.Level(c.MaxLevel), Rules: c.Rules,
	}
}

// ErrConnectionNotFound is the answer of a ConnectionSource for a connection that does not
// exist.
var ErrConnectionNotFound = errors.New("syncengine: connection not found")

// ErrCopyNotFound is the answer of a Store for a copy that does not exist for the organization.
var ErrCopyNotFound = errors.New("syncengine: copy not found")

// ConnectionSource gives the connection of an ID. The engine knows the connections table only
// through this interface.
type ConnectionSource interface {
	Connection(ctx context.Context, id uuid.UUID) (Connection, error)
}

// Provider is one calendar provider with the credential of one grant. An error is a
// *connector.Error: CodeReauthorize is a credential that is revoked or invalid after the
// provider tried to renew it, CodeNotFound an event or a calendar that is gone, CodeThrottled a
// pause with RetryAfter, CodeForbidden a calendar the credential may not write.
type Provider interface {
	// ListWindow lists the events of the calendar in the rolling window around now, with the
	// marker of each copy in Event.Marker.
	ListWindow(ctx context.Context, calendarID string, now time.Time) ([]connector.Event, error)
	Create(ctx context.Context, calendarID, copyID string, c connector.Copy) (targetID string, err error)
	Update(ctx context.Context, calendarID, targetID, copyID string, c connector.Copy) error
	Delete(ctx context.Context, calendarID, targetID string) error
}

// Providers gives the Provider of a grant. It fetches and refreshes the credential.
type Providers interface {
	Provider(ctx context.Context, organizationID, grantID uuid.UUID) (Provider, error)
}

// Copy is one row of the copies table. It holds IDs and a hash, never content.
type Copy struct {
	ID             uuid.UUID
	OrganizationID uuid.UUID
	ConnectionID   uuid.UUID
	// Key is the source_instance_key: the ID of the source occurrence.
	Key string
	// TargetEventID is empty until the target event is created and its ID is saved.
	TargetEventID string
	ContentHash   []byte
	State         State
	// NeedsAttentionSince is set exactly when State is StateNeedsAttention.
	NeedsAttentionSince *time.Time
}

// ConnectionRef names a connection and its organization.
type ConnectionRef struct {
	OrganizationID uuid.UUID
	ConnectionID   uuid.UUID
}

// Store is the copies table. Every method but ExpiredConnections is bound to an organization.
type Store interface {
	// List returns every copy of the connection.
	List(ctx context.Context, organizationID, connectionID uuid.UUID) ([]Copy, error)
	// Insert adds a copy in state synced with an empty target ID.
	Insert(ctx context.Context, c Copy, now time.Time) error
	// SaveTarget sets the target event ID and the hash of a copy.
	SaveTarget(ctx context.Context, organizationID, id uuid.UUID, targetEventID string, hash []byte, now time.Time) error
	// SetState moves the copies of the connection that are in one of the states in from to the
	// state to, and returns how many moved. The time of StateNeedsAttention is now.
	SetState(ctx context.Context, organizationID, connectionID uuid.UUID, from []State, to State, now time.Time) (int64, error)
	// ExpireToRemoving moves the needs_attention copies of the connection that wait since before
	// or longer to removing, and returns how many moved.
	ExpireToRemoving(ctx context.Context, organizationID, connectionID uuid.UUID, before, now time.Time) (int64, error)
	// Delete removes the row of a copy.
	Delete(ctx context.Context, organizationID, id uuid.UUID) error
	// ExpiredConnections returns at most limit connections, of any organization, that have
	// needs_attention copies waiting since before or longer.
	ExpiredConnections(ctx context.Context, before time.Time, limit int) ([]ConnectionRef, error)
}

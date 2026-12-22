// SPDX-License-Identifier: Elastic-2.0

package calendar

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
)

// Watchable is a calendar that is worth a push channel: it is tracked and the source of an
// active connection.
type Watchable struct {
	ID                 uuid.UUID
	ProviderCalendarID string
}

// WatchableCalendars returns the calendars of the grant that are worth a push channel.
func (w *Work) WatchableCalendars(ctx context.Context) ([]Watchable, error) {
	rows, err := w.q.ListWatchableCalendarsOfGrant(ctx, sqlcgen.ListWatchableCalendarsOfGrantParams{
		GrantID: w.row.ID, OrganizationID: w.row.OrganizationID,
	})
	if err != nil {
		return nil, fmt.Errorf("list the watchable calendars: %w", err)
	}
	out := make([]Watchable, 0, len(rows))
	for _, r := range rows {
		out = append(out, Watchable{ID: r.ID, ProviderCalendarID: r.ProviderCalendarID})
	}
	return out, nil
}

// Channel is a stored push channel. The hash of its token is not here: nothing but the webhook
// reads it.
type Channel struct {
	ID                 uuid.UUID
	CalendarID         uuid.UUID
	ProviderCalendarID string
	ResourceID         string
	ExpiresAt          time.Time
	RenewAt            time.Time
	CreatedAt          time.Time
}

// Channels returns the push channels of the calendars of the grant.
func (w *Work) Channels(ctx context.Context) ([]Channel, error) {
	rows, err := w.q.ListPushChannelsOfGrant(ctx, sqlcgen.ListPushChannelsOfGrantParams{
		GrantID: w.row.ID, OrganizationID: w.row.OrganizationID,
	})
	if err != nil {
		return nil, fmt.Errorf("list the push channels: %w", err)
	}
	out := make([]Channel, 0, len(rows))
	for _, r := range rows {
		out = append(out, Channel{
			ID: r.ID, CalendarID: r.CalendarID, ProviderCalendarID: r.ProviderCalendarID,
			ResourceID: r.ProviderResourceID, ExpiresAt: r.ExpiresAt, RenewAt: r.RenewAt, CreatedAt: r.CreatedAt,
		})
	}
	return out, nil
}

// NewChannel is a push channel to store. TokenHash is the SHA-256 of the token.
type NewChannel struct {
	ID         uuid.UUID
	CalendarID uuid.UUID
	ResourceID string
	TokenHash  []byte
	ExpiresAt  time.Time
	RenewAt    time.Time
}

// AddChannel stores a push channel of a calendar of the grant.
func (w *Work) AddChannel(ctx context.Context, c NewChannel) error {
	if err := w.q.InsertPushChannel(ctx, sqlcgen.InsertPushChannelParams{
		ID: c.ID, OrganizationID: w.row.OrganizationID, CalendarID: c.CalendarID,
		Provider: w.row.Provider, ProviderResourceID: c.ResourceID, TokenHash: c.TokenHash, ExpiresAt: c.ExpiresAt, RenewAt: c.RenewAt,
		CreatedAt: w.store.now(),
	}); err != nil {
		return fmt.Errorf("store the push channel: %w", err)
	}
	return nil
}

// RenewChannel stores the new end of a push channel that the provider renewed in place.
func (w *Work) RenewChannel(ctx context.Context, id uuid.UUID, expiresAt, renewAt time.Time) error {
	if err := w.q.RenewPushChannel(ctx, sqlcgen.RenewPushChannelParams{
		ID: id, OrganizationID: w.row.OrganizationID, ExpiresAt: expiresAt, RenewAt: renewAt,
	}); err != nil {
		return fmt.Errorf("store the renewed push channel: %w", err)
	}
	return nil
}

// RemoveChannel deletes a push channel row.
func (w *Work) RemoveChannel(ctx context.Context, id uuid.UUID) error {
	if err := w.q.DeletePushChannel(ctx, sqlcgen.DeletePushChannelParams{ID: id, OrganizationID: w.row.OrganizationID}); err != nil {
		return fmt.Errorf("delete the push channel: %w", err)
	}
	return nil
}

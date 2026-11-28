// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package mirror

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/storage"
	"github.com/ostendorf-cloud/calbridge/internal/sync"
)

// Pusher opens and closes a provider's change notification channels for
// the calendars an edge reads. *google.Watcher implements it.
//
// Watch has to be idempotent: the service calls it for every edge on every
// pass, and a calendar that already has a channel keeps it. A failure of
// either call is logged and never fails a pass, since the scheduled pass
// is the floor and needs no notification.
type Pusher interface {
	Watch(ctx context.Context, cred provider.Credential, calendarID string) error
	Unwatch(ctx context.Context, cred provider.Credential, calendarID string) error
}

// pushes reports whether the endpoint is one a channel can be opened for:
// a service built with a Pusher, and a provider that declares push
// notifications. CalDAV profiles cannot declare them.
func (s *Service) pushes(endpoint sync.Endpoint) bool {
	return s.pusher != nil &&
		endpoint.Connector != nil &&
		endpoint.Connector.Capabilities().PushNotifications
}

// watchTimeout bounds the binding and the channel call for one edge.
const watchTimeout = 30 * time.Second

// watchUser makes sure every edge of the user has a channel on its source
// calendar. It runs before the engine's pass, which binds the same edges
// again on its own, so a channel is open before the pass reads. The caller
// holds the user's lock.
func (s *Service) watchUser(ctx context.Context, userID uuid.UUID) {
	if s.pusher == nil {
		return
	}

	var edges []storage.Edge

	if err := s.store.WithUser(ctx, userID, func(ctx context.Context) error {
		found, err := s.store.Edges().List(ctx)
		if err != nil {
			return err
		}
		edges = found

		return nil
	}); err != nil {
		s.log.Warn("list the edges to watch", "user", userID, "reason", reason(err))

		return
	}

	for _, edge := range edges {
		if ctx.Err() != nil {
			return
		}

		s.watchEdge(ctx, edge)
	}
}

// watchEdge binds one edge and makes sure its source calendar has a
// channel. A binding that fails is the engine's to report, so it is not
// logged twice.
func (s *Service) watchEdge(ctx context.Context, edge storage.Edge) {
	if s.pusher == nil {
		return
	}

	ctx, cancel := context.WithTimeout(ctx, watchTimeout)
	defer cancel()

	binding, err := s.binder.Bind(ctx, edge)
	if err != nil {
		return
	}

	s.watch(ctx, edge, binding.Source)
}

// watch makes sure the calendar an edge reads has a channel. It runs for
// every edge on every pass and again for a new edge, so a restart, which
// loses the channels held in memory, rebuilds them with the first pass.
func (s *Service) watch(ctx context.Context, edge storage.Edge, source sync.Endpoint) {
	if !s.pushes(source) {
		return
	}

	if err := s.pusher.Watch(ctx, source.Credential, source.CalendarID); err != nil {
		s.log.Warn("watch the source calendar of an edge", "edge", edge.ID, "reason", reason(err))
	}
}

// unwatch stops the channel of the calendar a deleted edge read, when no
// other edge reads it.
//
// Only the owner's scope can tell. An edge of a grantee sits in the
// grantee's scope, out of the owner's reach, so a calendar with any grant
// keeps its channel. A calendar shared with somebody is never stopped from
// the grantee's side either: the channel belongs to the owner's connection
// and the owner's own edges may still read it. The edge it leaves open is
// one more channel until it expires, and a pass over any edge that still
// reads the calendar opens it again if it was stopped too early.
func (s *Service) unwatch(ctx context.Context, edge storage.Edge, source sync.Endpoint) {
	if !s.pushes(source) {
		return
	}

	stop, err := s.sourceUnused(ctx, edge)
	if err != nil {
		s.log.Warn("decide whether to stop the channel of a calendar", "edge", edge.ID, "reason", reason(err))

		return
	}

	if !stop {
		return
	}

	if err := s.pusher.Unwatch(ctx, source.Credential, source.CalendarID); err != nil {
		s.log.Warn("stop the channel of the source calendar of an edge", "edge", edge.ID, "reason", reason(err))
	}
}

// sourceUnused reports whether the calendar the deleted edge read belongs
// to the edge's user, is shared with nobody and is read by no remaining
// edge of theirs.
func (s *Service) sourceUnused(ctx context.Context, edge storage.Edge) (bool, error) {
	var unused bool

	err := s.store.WithUser(ctx, edge.UserID, func(ctx context.Context) error {
		if _, err := s.store.Calendars().FindByID(ctx, edge.SourceCalendarID); err != nil {
			if errors.Is(err, storage.ErrNotFound) {
				return nil
			}

			return err
		}

		edges, err := s.store.Edges().ListByCalendar(ctx, edge.SourceCalendarID)
		if err != nil {
			return err
		}

		for _, other := range edges {
			if other.SourceCalendarID == edge.SourceCalendarID {
				return nil
			}
		}

		grants, err := s.store.CalendarGrants().List(ctx)
		if err != nil {
			return err
		}

		for _, grant := range grants {
			if grant.CalendarID == edge.SourceCalendarID {
				return nil
			}
		}

		unused = true

		return nil
	})
	if err != nil {
		return false, err
	}

	return unused, nil
}

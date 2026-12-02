// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package mirror

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/storage"
	"github.com/ostendorf-cloud/calbridge/internal/sync"
)

var (
	// ErrNoOAuth is returned when the service has no connector that signs
	// in through a consent screen, so there is nothing to connect.
	ErrNoOAuth = errors.New("no oauth connector is configured for the provider")

	// ErrGrantRemains is what an OAuth implementation wraps when ending the
	// grant is not something the provider's API offers. The credential is
	// dropped on this side and the grant ends when the person removes the
	// application's access in their account. A disconnect treats it as
	// done.
	ErrGrantRemains = errors.New("the provider keeps the grant until the account owner removes it")

	// ErrConsentIncomplete is what an OAuth implementation wraps when the
	// person finished the consent screen without granting what calbridge
	// needs, such as unticking the calendar scope. Reconnecting fixes it.
	ErrConsentIncomplete = errors.New("the consent did not grant what calbridge needs")

	// ErrConnectionInUse is returned when an edge or a share still names a
	// calendar of the connection. The person removes those first.
	ErrConnectionInUse = errors.New("an edge or a share still uses the connection")
)

const (
	// revokeTimeout bounds the best effort revocation that follows a
	// connection that could not be stored.
	revokeTimeout = 30 * time.Second
)

// OAuth is the connector side of a connection made through a consent
// screen. cmd/calbridge adapts the Google and Microsoft connectors to it,
// so this package holds no provider's types.
//
// Revoke may return an error wrapping ErrGrantRemains once it has dropped
// everything this side holds.
type OAuth interface {
	// Provider is the id the connector is registered under, which is also
	// the provider of the connections it makes.
	Provider() provider.ID
	// Label is the display name of a connection when the provider names no
	// better one.
	Label() string
	// NewVerifier returns a fresh PKCE code verifier. The caller keeps it
	// for the length of one consent.
	NewVerifier() (string, error)
	// AuthURL is where the browser goes to consent. state is the caller's
	// anti-forgery value, and only the challenge of verifier leaves the
	// process.
	AuthURL(state, verifier string) (string, error)
	// Exchange trades the code the browser came back with for a credential,
	// proving it with the verifier AuthURL derived its challenge from.
	// No connection row exists yet, so the credential is not bound to one.
	Exchange(ctx context.Context, code, verifier string) (provider.Credential, error)
	// Encode serialises the credential into the stored form.
	Encode(cred provider.Credential) ([]byte, error)
	// Calendars lists the calendars the credential reaches.
	Calendars(ctx context.Context, cred provider.Credential) ([]provider.Calendar, error)
	// Revoke ends the grant at the provider.
	Revoke(ctx context.Context, cred provider.Credential) error
}

// NewVerifier returns the PKCE code verifier of a new consent flow with
// the given provider. The caller signs it into the cookie beside the
// state. A provider with no OAuth connector returns ErrNoOAuth.
func (s *Service) NewVerifier(id provider.ID) (string, error) {
	oauth, ok := s.oauth[id]
	if !ok {
		return "", ErrNoOAuth
	}

	verifier, err := oauth.NewVerifier()
	if err != nil {
		return "", fmt.Errorf("create a code verifier: %w", err)
	}

	return verifier, nil
}

// AuthURL returns the consent address for a flow the caller has signed
// state and verifier into a cookie for.
func (s *Service) AuthURL(id provider.ID, state, verifier string) (string, error) {
	oauth, ok := s.oauth[id]
	if !ok {
		return "", ErrNoOAuth
	}

	url, err := oauth.AuthURL(state, verifier)
	if err != nil {
		return "", fmt.Errorf("build the consent address: %w", err)
	}

	return url, nil
}

// Connect finishes a consent: it trades the code for a credential, reads
// the calendars the credential reaches and stores the connection with one
// row per calendar. The rows are written once, in one scope, after every
// provider call, so none of those calls sits inside a transaction.
//
// Discovery runs once, here. Every calendar is stored unmanaged: calbridge
// created none of them, so tearing down the last edge that names one never
// deletes it at the provider.
//
// A connection that could not be stored is revoked again, so a failed
// callback leaves no grant at the provider that nothing here knows about.
func (s *Service) Connect(
	ctx context.Context,
	id provider.ID,
	userID uuid.UUID,
	code, verifier string,
) (storage.Connection, error) {
	oauth, ok := s.oauth[id]
	if !ok {
		return storage.Connection{}, ErrNoOAuth
	}

	credential, err := oauth.Exchange(ctx, code, verifier)
	if err != nil {
		return storage.Connection{}, fmt.Errorf("exchange the authorisation code: %w", err)
	}

	found, err := oauth.Calendars(ctx, credential)
	if err != nil {
		s.revokeQuietly(ctx, oauth, credential)

		return storage.Connection{}, fmt.Errorf("discover the calendars: %w", err)
	}

	stored, err := oauth.Encode(credential)
	if err != nil {
		s.revokeQuietly(ctx, oauth, credential)

		return storage.Connection{}, fmt.Errorf("encode the credential: %w", err)
	}

	name := oauth.Label()

	for _, calendar := range found {
		if calendar.Primary && calendar.Name != "" {
			name = calendar.Name
		}
	}

	var done storage.Connection

	if err := s.store.WithUser(ctx, userID, func(ctx context.Context) error {
		connection, err := s.store.Connections().Create(ctx, storage.Connection{
			UserID:      userID,
			Provider:    storage.ConnectionProvider(oauth.Provider()),
			DisplayName: name,
			Credentials: stored,
		})
		if err != nil {
			return fmt.Errorf("create the connection: %w", err)
		}

		done = connection

		for _, calendar := range found {
			if calendar.ID == "" {
				continue
			}

			calendarName := calendar.Name
			if calendarName == "" {
				calendarName = calendar.ID
			}

			if _, err := s.store.Calendars().Create(ctx, storage.Calendar{
				UserID:       userID,
				ConnectionID: connection.ID,
				ExternalID:   calendar.ID,
				Name:         calendarName,
			}); err != nil {
				return fmt.Errorf("create a calendar: %w", err)
			}
		}

		return nil
	}); err != nil {
		s.revokeQuietly(ctx, oauth, credential)

		return storage.Connection{}, err
	}

	return done, nil
}

// revokeQuietly ends a grant nothing stored. It runs on a context the
// request cannot cancel, since the request may be what failed, and it only
// logs: the caller already has an error to report.
//
// A provider that cannot end a grant from here answers ErrGrantRemains.
// That is logged at info level: the grant stays at the provider until the
// person removes it there, and no retry changes that.
func (s *Service) revokeQuietly(ctx context.Context, oauth OAuth, credential provider.Credential) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), revokeTimeout)
	defer cancel()

	err := oauth.Revoke(ctx, credential)

	switch {
	case err == nil:
	case errors.Is(err, ErrGrantRemains):
		s.log.Info("a grant that could not be stored stays at the provider", "provider", oauth.Provider())
	default:
		s.log.Warn("revoke a grant that could not be stored", "reason", reason(err))
	}
}

// Disconnect removes one of a user's connections.
//
// It refuses with ErrConnectionInUse while an edge or a share names a
// calendar of the connection, before anything else happens. After that it
// stops the connection's channels, best effort and logged, then revokes
// the grant at the provider, and only then deletes the calendar rows and
// the connection row. The channels go first because stopping one needs
// the token, and the revocation kills it. A revocation that fails is
// returned and the row stays, so the person can retry and the token is
// never left at the provider with no row to find it by.
//
// The foreign keys from calendars to connections and from edges to
// calendars carry no ON DELETE action, so the rows go calendars first and
// the check for edges runs again in the same scope as the delete.
func (s *Service) Disconnect(ctx context.Context, userID, connectionID uuid.UUID) error {
	unlock, err := s.lock(ctx, userID)
	if err != nil {
		return err
	}
	defer unlock()

	calendars, err := s.claim(ctx, userID, connectionID)
	if err != nil {
		return err
	}

	connector, credential, err := s.binder.Connect(ctx, userID, connectionID)
	if err != nil {
		return err
	}

	if s.pushes(sync.Endpoint{Connector: connector, Credential: credential}) {
		for _, calendar := range calendars {
			if err := s.pusher.Unwatch(ctx, credential, calendar.ExternalID); err != nil {
				s.log.Warn("stop a channel of a connection that is being removed",
					"connection", connectionID, "reason", reason(err))
			}
		}
	}

	if oauth, ok := s.oauth[connector.ID()]; ok {
		// A provider that no longer accepts the credential has nothing
		// left to revoke: the grant is gone already, and holding the row
		// back would leave the person unable to remove the account.
		//
		// A provider with no revocation call has dropped what this side
		// held and keeps the grant. That is as done as this side can make
		// it, so the rows go and the grant is noted.
		err := oauth.Revoke(ctx, credential)

		switch {
		case err == nil:
		case errors.Is(err, provider.ErrCredentialRejected):
			s.log.Info("the grant of a connection was already gone", "connection", connectionID)
		case errors.Is(err, ErrGrantRemains):
			s.log.Info("the grant of a removed connection stays at the provider until its owner ends it",
				"connection", connectionID, "provider", connector.ID())
		default:
			return fmt.Errorf("revoke the connection %s: %w", connectionID, err)
		}
	}

	return s.store.WithUser(ctx, userID, func(ctx context.Context) error {
		current, err := s.calendarsOf(ctx, connectionID)
		if err != nil {
			return err
		}

		if err := s.refuseInUse(ctx, current); err != nil {
			return err
		}

		for _, calendar := range current {
			if err := s.store.Calendars().Delete(ctx, calendar.ID); err != nil {
				return fmt.Errorf("delete a calendar of connection %s: %w", connectionID, err)
			}
		}

		if err := s.store.Connections().Delete(ctx, connectionID); err != nil {
			return fmt.Errorf("delete connection %s: %w", connectionID, err)
		}

		return nil
	})
}

// claim reads the connection's calendars and refuses while any is in use.
// ErrNotFound means the user has no such connection.
func (s *Service) claim(ctx context.Context, userID, connectionID uuid.UUID) ([]storage.Calendar, error) {
	var calendars []storage.Calendar

	err := s.store.WithUser(ctx, userID, func(ctx context.Context) error {
		if _, err := s.store.Connections().FindByID(ctx, connectionID); err != nil {
			return err
		}

		found, err := s.calendarsOf(ctx, connectionID)
		if err != nil {
			return err
		}

		calendars = found

		return s.refuseInUse(ctx, found)
	})
	if err != nil {
		return nil, fmt.Errorf("check connection %s: %w", connectionID, err)
	}

	return calendars, nil
}

// calendarsOf lists the calendars of one connection. The caller holds a
// user scope.
func (s *Service) calendarsOf(ctx context.Context, connectionID uuid.UUID) ([]storage.Calendar, error) {
	all, err := s.store.Calendars().List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list calendars: %w", err)
	}

	var found []storage.Calendar

	for _, calendar := range all {
		if calendar.ConnectionID == connectionID {
			found = append(found, calendar)
		}
	}

	return found, nil
}

// refuseInUse returns ErrConnectionInUse when an edge of this user names
// one of the calendars, or any grant names one. A grant makes the
// calendar's edges the grantee's, out of this scope's reach, so the grant
// itself is the signal that something may still read it.
func (s *Service) refuseInUse(ctx context.Context, calendars []storage.Calendar) error {
	named := make(map[uuid.UUID]struct{}, len(calendars))
	for _, calendar := range calendars {
		named[calendar.ID] = struct{}{}
	}

	edges, err := s.store.Edges().List(ctx)
	if err != nil {
		return fmt.Errorf("list edges: %w", err)
	}

	for _, edge := range edges {
		_, source := named[edge.SourceCalendarID]
		_, target := named[edge.TargetCalendarID]

		if source || target {
			return ErrConnectionInUse
		}
	}

	grants, err := s.store.CalendarGrants().List(ctx)
	if err != nil {
		return fmt.Errorf("list grants: %w", err)
	}

	for _, grant := range grants {
		if _, ok := named[grant.CalendarID]; ok {
			return ErrConnectionInUse
		}
	}

	return nil
}

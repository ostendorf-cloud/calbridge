// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package mirror_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/mirror"
	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/providertest"
	"github.com/ostendorf-cloud/calbridge/internal/storage"
)

// fakeOAuth stands in for the Google connector's consent side.
type fakeOAuth struct {
	events *eventLog

	calendars   []provider.Calendar
	exchangeErr error
	listErr     error
	encodeErr   error
	revokeErr   error

	// id is the provider the fake answers for. Empty is the provider of
	// providertest.
	id provider.ID

	authState        string
	authVerifier     string
	exchangeCode     string
	exchangeVerifier string
	revoked          int
}

// fakeVerifier is the code verifier the fake connector hands out.
const fakeVerifier = "fake-verifier"

func (f *fakeOAuth) Provider() provider.ID {
	if f.id != "" {
		return f.id
	}

	return providertest.ProviderID
}

func (*fakeOAuth) Label() string { return "Fake Calendar" }

func (*fakeOAuth) NewVerifier() (string, error) { return fakeVerifier, nil }

func (f *fakeOAuth) AuthURL(state, verifier string) (string, error) {
	f.authState = state
	f.authVerifier = verifier

	return "https://consent.example.com/?state=" + state, nil
}

func (f *fakeOAuth) Exchange(_ context.Context, code, verifier string) (provider.Credential, error) {
	f.exchangeCode = code
	f.exchangeVerifier = verifier

	if f.exchangeErr != nil {
		return nil, f.exchangeErr
	}

	return providertest.CredentialFor("placeholder"), nil
}

func (f *fakeOAuth) Encode(provider.Credential) ([]byte, error) {
	if f.encodeErr != nil {
		return nil, f.encodeErr
	}

	return []byte(validCredential), nil
}

func (f *fakeOAuth) Calendars(context.Context, provider.Credential) ([]provider.Calendar, error) {
	return f.calendars, f.listErr
}

func (f *fakeOAuth) Revoke(context.Context, provider.Credential) error {
	f.revoked++

	if f.events != nil {
		f.events.add("revoke")
	}

	return f.revokeErr
}

func newOAuthService(
	t *testing.T,
	w *world,
	oauth mirror.OAuth,
	pusher mirror.Pusher,
	logs *logBuffer,
) *mirror.Service {
	t.Helper()

	return newOAuthServiceFor(t, w, pusher, logs, oauth)
}

// newOAuthServiceFor builds a service that offers every given connector.
func newOAuthServiceFor(
	t *testing.T,
	w *world,
	pusher mirror.Pusher,
	logs *logBuffer,
	oauth ...mirror.OAuth,
) *mirror.Service {
	t.Helper()

	opts := mirror.Options{
		Store:    w.store,
		Engine:   newFakeEngine(w.store),
		Binder:   newBinder(t, w),
		Interval: time.Hour,
		OAuth:    oauth,
		Pusher:   pusher,
	}

	if logs != nil {
		opts.Logger = slog.New(slog.NewTextHandler(logs, nil))
	}

	service, err := mirror.New(opts)
	if err != nil {
		t.Fatalf("mirror.New() error = %v", err)
	}

	return service
}

// connectionsOf lists a user's connections and calendars.
func connectionsOf(t *testing.T, w *world, userID uuid.UUID) ([]storage.Connection, []storage.Calendar) {
	t.Helper()

	var (
		connections []storage.Connection
		calendars   []storage.Calendar
	)

	err := w.store.WithUser(context.Background(), userID, func(ctx context.Context) error {
		var err error

		if connections, err = w.store.Connections().List(ctx); err != nil {
			return err
		}

		calendars, err = w.store.Calendars().List(ctx)

		return err
	})
	if err != nil {
		t.Fatalf("list connections: %v", err)
	}

	return connections, calendars
}

func TestService_AuthURL(t *testing.T) {
	t.Parallel()

	t.Run("builds the address for the caller's state", func(t *testing.T) {
		t.Parallel()

		oauth := &fakeOAuth{}
		service := newOAuthService(t, newWorld(t), oauth, nil, nil)

		got, err := service.AuthURL(providertest.ProviderID, "abc", "the-verifier")
		if err != nil {
			t.Fatalf("AuthURL() error = %v", err)
		}

		if oauth.authState != "abc" || !strings.Contains(got, "state=abc") {
			t.Errorf("AuthURL() = %q with state %q, want the caller's state", got, oauth.authState)
		}

		if oauth.authVerifier != "the-verifier" {
			t.Errorf("AuthURL saw verifier %q, want the caller's", oauth.authVerifier)
		}
	})

	t.Run("hands out the connector's verifier", func(t *testing.T) {
		t.Parallel()

		service := newOAuthService(t, newWorld(t), &fakeOAuth{}, nil, nil)

		got, err := service.NewVerifier(providertest.ProviderID)
		if err != nil {
			t.Fatalf("NewVerifier() error = %v", err)
		}

		if got != fakeVerifier {
			t.Errorf("NewVerifier() = %q, want the connector's %q", got, fakeVerifier)
		}
	})

	t.Run("without a connector there is nothing to connect", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)

		plain, err := mirror.New(mirror.Options{
			Store:    w.store,
			Engine:   newFakeEngine(w.store),
			Binder:   newBinder(t, w),
			Interval: time.Hour,
		})
		if err != nil {
			t.Fatalf("mirror.New() error = %v", err)
		}

		if _, err := plain.NewVerifier(providertest.ProviderID); !errors.Is(err, mirror.ErrNoOAuth) {
			t.Errorf("NewVerifier() error = %v, want ErrNoOAuth", err)
		}

		if _, err := plain.AuthURL(providertest.ProviderID, "abc", "verifier"); !errors.Is(err, mirror.ErrNoOAuth) {
			t.Errorf("AuthURL() error = %v, want ErrNoOAuth", err)
		}

		if _, err := plain.Connect(
			context.Background(), providertest.ProviderID, w.grantee, "code", "verifier",
		); !errors.Is(err, mirror.ErrNoOAuth) {
			t.Errorf("Connect() error = %v, want ErrNoOAuth", err)
		}
	})
}

func TestService_Connect(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("stores the connection and every calendar it reaches, unmanaged", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)
		oauth := &fakeOAuth{calendars: []provider.Calendar{
			{ID: "work", Name: "Work"},
			{ID: "me@example.com", Name: "Me", Primary: true},
		}}

		user := uuid.New()

		connection, err := newOAuthService(t, w, oauth, nil, nil).Connect(
			ctx, providertest.ProviderID, user, "code", "the-verifier")
		if err != nil {
			t.Fatalf("Connect() error = %v", err)
		}

		if oauth.exchangeCode != "code" || oauth.exchangeVerifier != "the-verifier" {
			t.Errorf("Exchange saw code %q and verifier %q, want the caller's", oauth.exchangeCode, oauth.exchangeVerifier)
		}

		connections, calendars := connectionsOf(t, w, user)
		if len(connections) != 1 || connections[0].ID != connection.ID {
			t.Fatalf("connections = %+v, want the returned one", connections)
		}

		if connection.DisplayName != "Me" {
			t.Errorf("DisplayName = %q, want the primary calendar's name", connection.DisplayName)
		}

		if string(connection.Credentials) != validCredential {
			t.Errorf("Credentials = %q, want the encoded form", connection.Credentials)
		}

		if len(calendars) != 2 {
			t.Fatalf("calendars = %+v, want both", calendars)
		}

		for _, calendar := range calendars {
			if calendar.Managed {
				t.Errorf("calendar %q is managed, want discovered calendars left unmanaged", calendar.ExternalID)
			}

			if calendar.ConnectionID != connection.ID {
				t.Errorf("calendar %q belongs to %s, want %s", calendar.ExternalID, calendar.ConnectionID, connection.ID)
			}
		}
	})

	t.Run("a consent that granted too little is returned as it is and stores nothing", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)
		oauth := &fakeOAuth{exchangeErr: fmt.Errorf("scope: %w", mirror.ErrConsentIncomplete)}
		user := uuid.New()

		_, err := newOAuthService(t, w, oauth, nil, nil).Connect(ctx, providertest.ProviderID, user, "code", "verifier")
		if !errors.Is(err, mirror.ErrConsentIncomplete) {
			t.Fatalf("Connect() error = %v, want ErrConsentIncomplete", err)
		}

		if connections, _ := connectionsOf(t, w, user); len(connections) != 0 {
			t.Errorf("connections = %+v, want none", connections)
		}
	})

	t.Run("revokes the grant when the calendars cannot be listed", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)
		oauth := &fakeOAuth{listErr: errors.New("list refused")}
		user := uuid.New()

		if _, err := newOAuthService(t, w, oauth, nil, nil).Connect(
			ctx, providertest.ProviderID, user, "code", "verifier",
		); err == nil {
			t.Fatal("Connect() error = nil, want the listing failure")
		}

		if oauth.revoked != 1 {
			t.Errorf("revoked %d times, want once so no grant is left without a row", oauth.revoked)
		}

		if connections, _ := connectionsOf(t, w, user); len(connections) != 0 {
			t.Errorf("connections = %+v, want none", connections)
		}
	})

	t.Run("a grant the provider keeps is logged as such, not as a failed revocation", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)
		oauth := &fakeOAuth{
			listErr:   errors.New("list refused"),
			revokeErr: fmt.Errorf("no revocation call: %w", mirror.ErrGrantRemains),
		}

		var logs logBuffer

		_, err := newOAuthService(t, w, oauth, nil, &logs).Connect(
			ctx, providertest.ProviderID, uuid.New(), "code", "verifier")
		if err == nil {
			t.Fatal("Connect() error = nil, want the listing failure")
		}

		if errors.Is(err, mirror.ErrGrantRemains) {
			t.Errorf("Connect() error = %v, want the listing failure and not the revocation outcome", err)
		}

		got := logs.String()
		if !strings.Contains(got, "stays at the provider") || strings.Contains(got, "level=WARN") {
			t.Errorf("the log must note the kept grant and carry no warning:\n%s", got)
		}
	})

	t.Run("routes to the connector of the named provider", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)
		mine := &fakeOAuth{calendars: []provider.Calendar{{ID: "mine", Name: "Mine"}}}
		other := &fakeOAuth{id: "other", calendars: []provider.Calendar{{ID: "theirs", Name: "Theirs"}}}
		user := uuid.New()

		service := newOAuthServiceFor(t, w, nil, nil, mine, other)

		url, err := service.AuthURL("other", "abc", "the-verifier")
		if err != nil {
			t.Fatalf("AuthURL() error = %v", err)
		}

		if other.authState != "abc" || mine.authState != "" || !strings.Contains(url, "state=abc") {
			t.Errorf("AuthURL reached the wrong connector: other saw %q, mine saw %q", other.authState, mine.authState)
		}

		connection, err := service.Connect(ctx, "other", user, "code", "the-verifier")
		if err != nil {
			t.Fatalf("Connect() error = %v", err)
		}

		if connection.Provider != "other" {
			t.Errorf("Provider = %q, want the connector's own id", connection.Provider)
		}

		if other.exchangeCode != "code" || mine.exchangeCode != "" {
			t.Errorf("Exchange reached the wrong connector: other saw %q, mine saw %q",
				other.exchangeCode, mine.exchangeCode)
		}

		if _, err := service.NewVerifier("unknown"); !errors.Is(err, mirror.ErrNoOAuth) {
			t.Errorf("NewVerifier() error = %v, want ErrNoOAuth for a provider nobody serves", err)
		}
	})

	t.Run("two connectors for one provider and a nil connector are refused", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)

		for name, oauth := range map[string][]mirror.OAuth{
			"twice": {&fakeOAuth{}, &fakeOAuth{}},
			"nil":   {nil},
		} {
			_, err := mirror.New(mirror.Options{
				Store:    w.store,
				Engine:   newFakeEngine(w.store),
				Binder:   newBinder(t, w),
				Interval: time.Hour,
				OAuth:    oauth,
			})
			if !errors.Is(err, mirror.ErrIncomplete) {
				t.Errorf("%s: mirror.New() error = %v, want ErrIncomplete", name, err)
			}
		}
	})

	t.Run("revokes the grant when the credential cannot be encoded", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)
		oauth := &fakeOAuth{encodeErr: errors.New("encode refused")}

		if _, err := newOAuthService(t, w, oauth, nil, nil).Connect(
			ctx, providertest.ProviderID, uuid.New(), "code", "verifier",
		); err == nil {
			t.Fatal("Connect() error = nil, want the encoding failure")
		}

		if oauth.revoked != 1 {
			t.Errorf("revoked %d times, want once", oauth.revoked)
		}
	})
}

func TestService_Disconnect(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	// freeConnection is a connection of the grantee that no edge and no
	// grant names.
	freeConnection := func(t *testing.T, w *world) (storage.Connection, storage.Calendar) {
		t.Helper()

		connection := w.connection(ctx, t, w.grantee, validCredential)

		return connection, w.calendar(ctx, t, w.grantee, connection, false)
	}

	t.Run("stops the channels before the token is revoked, then removes the rows", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)
		pushable(w)

		connection, calendar := freeConnection(t, w)
		events := &eventLog{}
		oauth := &fakeOAuth{events: events}
		pusher := &fakePusher{events: events}

		if err := newOAuthService(t, w, oauth, pusher, nil).Disconnect(ctx, w.grantee, connection.ID); err != nil {
			t.Fatalf("Disconnect() error = %v", err)
		}

		want := []string{"unwatch:" + calendar.ExternalID, "revoke"}
		got := events.all()

		if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
			t.Errorf("events = %v, want %v", got, want)
		}

		connections, calendars := connectionsOf(t, w, w.grantee)
		for _, remaining := range connections {
			if remaining.ID == connection.ID {
				t.Error("the connection row is still stored")
			}
		}

		for _, remaining := range calendars {
			if remaining.ConnectionID == connection.ID {
				t.Errorf("calendar %s of the connection is still stored", remaining.ID)
			}
		}
	})

	t.Run("a failed unwatch is logged and the removal goes on", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)
		pushable(w)

		connection, _ := freeConnection(t, w)
		oauth := &fakeOAuth{}
		pusher := &fakePusher{unwatched: fmt.Errorf("stop refused %s: %w", leakedText, provider.ErrCredentialRejected)}

		var logs logBuffer

		if err := newOAuthService(t, w, oauth, pusher, &logs).Disconnect(ctx, w.grantee, connection.ID); err != nil {
			t.Fatalf("Disconnect() error = %v", err)
		}

		if oauth.revoked != 1 {
			t.Errorf("revoked %d times, want once", oauth.revoked)
		}

		got := logs.String()
		if !strings.Contains(got, "reason=credential_refused") || strings.Contains(got, leakedText) {
			t.Errorf("the log must carry the reason and no provider text:\n%s", got)
		}
	})

	t.Run("keeps the rows when the revocation fails", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)
		connection, _ := freeConnection(t, w)
		oauth := &fakeOAuth{revokeErr: errors.New("revoke refused")}

		err := newOAuthService(t, w, oauth, nil, nil).Disconnect(ctx, w.grantee, connection.ID)
		if err == nil {
			t.Fatal("Disconnect() error = nil, want the revocation failure")
		}

		_, calendars := connectionsOf(t, w, w.grantee)

		var found bool

		for _, calendar := range calendars {
			found = found || calendar.ConnectionID == connection.ID
		}

		if !found {
			t.Error("the calendar rows are gone, want them kept so the person can retry")
		}
	})

	t.Run("a grant the provider no longer accepts does not hold the row back", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)
		connection, _ := freeConnection(t, w)
		oauth := &fakeOAuth{revokeErr: provider.ErrCredentialRejected}

		if err := newOAuthService(t, w, oauth, nil, nil).Disconnect(ctx, w.grantee, connection.ID); err != nil {
			t.Fatalf("Disconnect() error = %v, want the dead grant to count as revoked", err)
		}

		connections, _ := connectionsOf(t, w, w.grantee)
		for _, remaining := range connections {
			if remaining.ID == connection.ID {
				t.Error("the connection row is still stored")
			}
		}
	})

	t.Run("a provider that keeps the grant does not hold the row back", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)
		connection, _ := freeConnection(t, w)
		oauth := &fakeOAuth{revokeErr: fmt.Errorf("no revocation call: %w", mirror.ErrGrantRemains)}

		var logs logBuffer

		if err := newOAuthService(t, w, oauth, nil, &logs).Disconnect(ctx, w.grantee, connection.ID); err != nil {
			t.Fatalf("Disconnect() error = %v, want the kept grant to count as done", err)
		}

		connections, calendars := connectionsOf(t, w, w.grantee)
		for _, remaining := range connections {
			if remaining.ID == connection.ID {
				t.Error("the connection row is still stored")
			}
		}

		for _, remaining := range calendars {
			if remaining.ConnectionID == connection.ID {
				t.Errorf("calendar %s of the connection is still stored", remaining.ID)
			}
		}

		if !strings.Contains(logs.String(), "stays at the provider") {
			t.Errorf("the log must say the grant stays at the provider:\n%s", logs.String())
		}
	})

	t.Run("revokes through the connector of the connection's provider", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)
		connection, _ := freeConnection(t, w)
		mine := &fakeOAuth{}
		other := &fakeOAuth{id: "other"}

		service := newOAuthServiceFor(t, w, nil, nil, mine, other)
		if err := service.Disconnect(ctx, w.grantee, connection.ID); err != nil {
			t.Fatalf("Disconnect() error = %v", err)
		}

		if mine.revoked != 1 || other.revoked != 0 {
			t.Errorf("revoked %d and %d times, want the connection's own connector once and the other never",
				mine.revoked, other.revoked)
		}
	})

	t.Run("refuses while an edge names a calendar of the connection", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)
		pushable(w)
		w.edge(ctx, t, w.own.ID, storage.DetailLevelFull)

		events := &eventLog{}
		oauth := &fakeOAuth{events: events}
		pusher := &fakePusher{events: events}

		err := newOAuthService(t, w, oauth, pusher, nil).Disconnect(ctx, w.grantee, w.granteeConnection.ID)
		if !errors.Is(err, mirror.ErrConnectionInUse) {
			t.Fatalf("Disconnect() error = %v, want ErrConnectionInUse", err)
		}

		if got := events.all(); len(got) != 0 {
			t.Errorf("events = %v, want no channel stopped and no token revoked", got)
		}
	})

	t.Run("refuses while a grant names a calendar of the connection", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)
		oauth := &fakeOAuth{}

		err := newOAuthService(t, w, oauth, nil, nil).Disconnect(ctx, w.owner, w.ownerConnection.ID)
		if !errors.Is(err, mirror.ErrConnectionInUse) {
			t.Fatalf("Disconnect() error = %v, want ErrConnectionInUse", err)
		}

		if oauth.revoked != 0 {
			t.Errorf("revoked %d times, want none", oauth.revoked)
		}
	})

	t.Run("a connection of somebody else is not found", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)
		oauth := &fakeOAuth{}

		err := newOAuthService(t, w, oauth, nil, nil).Disconnect(ctx, w.grantee, w.ownerConnection.ID)
		if !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("Disconnect() error = %v, want ErrNotFound", err)
		}

		if oauth.revoked != 0 {
			t.Errorf("revoked %d times, want none", oauth.revoked)
		}
	})
}

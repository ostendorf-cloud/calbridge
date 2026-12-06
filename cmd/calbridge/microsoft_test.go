// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/httpapi"
	"github.com/ostendorf-cloud/calbridge/internal/mirror"
	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/provider/microsoft"
	"github.com/ostendorf-cloud/calbridge/internal/storage"
)

// microsoftEnv is the smallest environment that configures the client.
func microsoftEnv() map[string]string {
	return map[string]string{
		"APP_URL":                          "https://calbridge.example.com",
		"MICROSOFT_CALENDAR_CLIENT_ID":     "a-calendar-client",
		"MICROSOFT_CALENDAR_CLIENT_SECRET": "a-calendar-secret",
	}
}

func TestNewMicrosoftConnector(t *testing.T) {
	t.Parallel()

	t.Run("without a client there is no connector", func(t *testing.T) {
		t.Parallel()

		if got := newMicrosoftConnector(loadConfig(t, nil), nil); got != nil {
			t.Errorf("newMicrosoftConnector() = %v, want nil", got)
		}
	})

	t.Run("a configured client builds one that asks for consent at the mounted route", func(t *testing.T) {
		t.Parallel()

		connector := newMicrosoftConnector(loadConfig(t, microsoftEnv()), nil)
		if connector == nil {
			t.Fatal("newMicrosoftConnector() = nil, want a connector")
		}

		got, err := microsoftOAuth{connector: connector}.AuthURL("a-state", "a-verifier")
		if err != nil {
			t.Fatalf("AuthURL() error = %v", err)
		}

		parsed, err := url.Parse(got)
		if err != nil {
			t.Fatalf("parse the consent address: %v", err)
		}

		query := parsed.Query()

		if redirect := query.Get("redirect_uri"); !strings.HasSuffix(redirect, httpapi.MicrosoftConnectionCallbackPath) {
			t.Errorf("redirect_uri = %q, want it to end with the mounted route %q",
				redirect, httpapi.MicrosoftConnectionCallbackPath)
		}

		if query.Get("state") != "a-state" {
			t.Errorf("state = %q, want the caller's", query.Get("state"))
		}

		if query.Get("code_challenge") == "" || query.Get("code_challenge_method") != "S256" {
			t.Errorf("consent address %q carries no S256 code challenge", got)
		}

		if !strings.Contains(parsed.Path, "/organizations/") {
			t.Errorf("consent path = %q, want the default tenant", parsed.Path)
		}
	})

	t.Run("a configured tenant is the one asked", func(t *testing.T) {
		t.Parallel()

		env := microsoftEnv()
		env["MICROSOFT_CALENDAR_TENANT"] = "contoso.example"

		connector := newMicrosoftConnector(loadConfig(t, env), nil)

		got, err := microsoftOAuth{connector: connector}.AuthURL("a-state", "a-verifier")
		if err != nil {
			t.Fatalf("AuthURL() error = %v", err)
		}

		if !strings.Contains(got, "/contoso.example/") {
			t.Errorf("consent address %q does not name the configured tenant", got)
		}
	})
}

func TestMicrosoftOAuth(t *testing.T) {
	t.Parallel()

	adapter := microsoftOAuth{connector: microsoft.New()}

	t.Run("names its provider", func(t *testing.T) {
		t.Parallel()

		if adapter.Provider() != microsoft.ID {
			t.Errorf("Provider() = %q, want %q", adapter.Provider(), microsoft.ID)
		}
	})

	t.Run("a credential of another provider is refused", func(t *testing.T) {
		t.Parallel()

		_, err := adapter.Encode(foreignCredential{})
		if !errors.Is(err, provider.ErrCredentialMismatch) {
			t.Errorf("Encode() error = %v, want ErrCredentialMismatch", err)
		}
	})

	t.Run("an unconfigured connector builds no consent address", func(t *testing.T) {
		t.Parallel()

		if _, err := adapter.AuthURL("a-state", "a-verifier"); !errors.Is(err, microsoft.ErrNotConfigured) {
			t.Errorf("AuthURL() error = %v, want ErrNotConfigured", err)
		}
	})

	t.Run("a revocation that leaves the grant says so in the service's terms", func(t *testing.T) {
		t.Parallel()

		cred, err := microsoft.NewCredential(uuid.NewString(), "a-refresh-token")
		if err != nil {
			t.Fatalf("NewCredential() error = %v", err)
		}

		err = adapter.Revoke(context.Background(), cred)
		if !errors.Is(err, mirror.ErrGrantRemains) || !errors.Is(err, microsoft.ErrGrantRemains) {
			t.Errorf("Revoke() error = %v, want both ErrGrantRemains sentinels", err)
		}
	})
}

// exchangeDoer answers the token endpoint with one fixed body.
type exchangeDoer struct{ body string }

func (d exchangeDoer) Do(*http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(d.body)),
	}, nil
}

func TestMicrosoftOAuth_Exchange(t *testing.T) {
	t.Parallel()

	oauth := microsoft.OAuthConfig{
		ClientID:     "a-calendar-client",
		ClientSecret: "a-calendar-secret",
		RedirectURL:  "https://calbridge.example.com" + httpapi.MicrosoftConnectionCallbackPath,
	}

	tests := []struct {
		name    string
		body    string
		wantErr error
	}{
		{
			name: "a full consent yields a credential",
			body: `{"access_token":"at","refresh_token":"rt","expires_in":3600,"scope":"Calendars.ReadWrite offline_access"}`,
		},
		{
			name:    "a consent without the calendar permission is incomplete",
			body:    `{"access_token":"at","refresh_token":"rt","expires_in":3600,"scope":"User.Read"}`,
			wantErr: mirror.ErrConsentIncomplete,
		},
		{
			name:    "a consent without a refresh token is incomplete",
			body:    `{"access_token":"at","expires_in":3600,"scope":"Calendars.ReadWrite"}`,
			wantErr: mirror.ErrConsentIncomplete,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			connector := microsoft.New(microsoft.WithClient(exchangeDoer{body: tt.body}), microsoft.WithOAuth(oauth))

			cred, err := microsoftOAuth{connector: connector}.Exchange(context.Background(), "a-code", "a-verifier")
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Exchange() error = %v, want %v", err, tt.wantErr)
			}

			if tt.wantErr == nil && (cred == nil || cred.Provider() != microsoft.ID) {
				t.Errorf("Exchange() = %v, want a Microsoft credential", cred)
			}

			if tt.wantErr != nil && cred != nil {
				t.Errorf("Exchange() = %v, want no credential on error", cred)
			}
		})
	}
}

// fakeConnectionRepo records the credential writes the rotator makes.
type fakeConnectionRepo struct {
	storage.ConnectionRepository

	mu      sync.Mutex
	updated map[uuid.UUID][]byte
	failOn  error
}

func (f *fakeConnectionRepo) UpdateCredentials(_ context.Context, id uuid.UUID, credentials []byte) (storage.Connection, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.failOn != nil {
		return storage.Connection{}, f.failOn
	}

	if f.updated == nil {
		f.updated = map[uuid.UUID][]byte{}
	}

	f.updated[id] = credentials

	return storage.Connection{ID: id}, nil
}

// fakeCredentialStore runs the callback and notes whose scope it ran in.
type fakeCredentialStore struct {
	repo   *fakeConnectionRepo
	scopes []uuid.UUID
}

func (f *fakeCredentialStore) WithUser(ctx context.Context, userID uuid.UUID, fn func(context.Context) error) error {
	f.scopes = append(f.scopes, userID)

	return fn(ctx)
}

func (f *fakeCredentialStore) Connections() storage.ConnectionRepository { return f.repo }

type fakeOwners map[string]uuid.UUID

func (f fakeOwners) OwnerOf(connection string) (uuid.UUID, bool) {
	owner, ok := f[connection]

	return owner, ok
}

func TestCredentialRotator(t *testing.T) {
	t.Parallel()

	t.Run("writes the rotated token to the connection in its owner's scope", func(t *testing.T) {
		t.Parallel()

		repo := &fakeConnectionRepo{}
		store := &fakeCredentialStore{repo: repo}
		connection, owner := uuid.New(), uuid.New()

		rotator := &credentialRotator{store: store}
		rotator.bind(fakeOwners{connection.String(): owner})

		rotated, err := microsoft.NewCredential(connection.String(), "the-new-token")
		if err != nil {
			t.Fatalf("NewCredential() error = %v", err)
		}

		if err := rotator.rotate(context.Background(), rotated); err != nil {
			t.Fatalf("rotate() error = %v", err)
		}

		if len(store.scopes) != 1 || store.scopes[0] != owner {
			t.Errorf("write ran in scopes %v, want the owner's %v", store.scopes, owner)
		}

		got, err := microsoft.DecodeCredential(connection.String(), repo.updated[connection])
		if err != nil {
			t.Fatalf("the stored bytes do not decode: %v", err)
		}

		if got != rotated {
			t.Errorf("stored credential = %v, want the rotated one", got)
		}
	})

	t.Run("a refresh through the connector hands the new token over before using it", func(t *testing.T) {
		t.Parallel()

		repo := &fakeConnectionRepo{}
		store := &fakeCredentialStore{repo: repo}
		connection, owner := uuid.New(), uuid.New()

		rotator := &credentialRotator{store: store}
		rotator.bind(fakeOwners{connection.String(): owner})

		connector := microsoft.New(
			microsoft.WithClient(refreshDoer{}),
			microsoft.WithOAuth(microsoft.OAuthConfig{
				ClientID:     "a-calendar-client",
				ClientSecret: "a-calendar-secret",
				RedirectURL:  "https://calbridge.example.com" + httpapi.MicrosoftConnectionCallbackPath,
			}),
			microsoft.WithRotation(rotator.rotate),
		)

		cred, err := microsoft.NewCredential(connection.String(), "the-old-token")
		if err != nil {
			t.Fatalf("NewCredential() error = %v", err)
		}

		if _, err := connector.Calendars(context.Background(), cred); err != nil {
			t.Fatalf("Calendars() error = %v", err)
		}

		stored, err := microsoft.DecodeCredential(connection.String(), repo.updated[connection])
		if err != nil {
			t.Fatalf("no rotated credential was stored: %v", err)
		}

		want, err := microsoft.NewCredential(connection.String(), "the-rotated-token")
		if err != nil {
			t.Fatalf("NewCredential() error = %v", err)
		}

		if stored != want {
			t.Errorf("stored credential = %v, want the rotated one", stored)
		}
	})

	t.Run("a connection nobody resolved is refused and nothing is written", func(t *testing.T) {
		t.Parallel()

		repo := &fakeConnectionRepo{}
		rotator := &credentialRotator{store: &fakeCredentialStore{repo: repo}}
		rotator.bind(fakeOwners{})

		rotated, err := microsoft.NewCredential(uuid.NewString(), "the-new-token")
		if err != nil {
			t.Fatalf("NewCredential() error = %v", err)
		}

		if err := rotator.rotate(context.Background(), rotated); !errors.Is(err, errRotationUnbound) {
			t.Errorf("rotate() error = %v, want errRotationUnbound", err)
		}

		if len(repo.updated) != 0 {
			t.Errorf("wrote %d credentials, want none", len(repo.updated))
		}
	})

	t.Run("a rotator that was never bound refuses", func(t *testing.T) {
		t.Parallel()

		rotator := &credentialRotator{store: &fakeCredentialStore{repo: &fakeConnectionRepo{}}}

		rotated, err := microsoft.NewCredential(uuid.NewString(), "the-new-token")
		if err != nil {
			t.Fatalf("NewCredential() error = %v", err)
		}

		if err := rotator.rotate(context.Background(), rotated); !errors.Is(err, errRotationUnbound) {
			t.Errorf("rotate() error = %v, want errRotationUnbound", err)
		}
	})

	t.Run("a failed write fails the rotation and carries no token", func(t *testing.T) {
		t.Parallel()

		connection, owner := uuid.New(), uuid.New()
		repo := &fakeConnectionRepo{failOn: errors.New("database down")}
		rotator := &credentialRotator{store: &fakeCredentialStore{repo: repo}}
		rotator.bind(fakeOwners{connection.String(): owner})

		rotated, err := microsoft.NewCredential(connection.String(), "the-new-token")
		if err != nil {
			t.Fatalf("NewCredential() error = %v", err)
		}

		err = rotator.rotate(context.Background(), rotated)
		if err == nil {
			t.Fatal("rotate() error = nil, want the write failure")
		}

		if strings.Contains(err.Error(), "the-new-token") {
			t.Errorf("rotate() error %q carries the token", err)
		}
	})
}

// refreshDoer answers a token refresh with a rotated refresh token and
// every other request with an empty calendar list.
type refreshDoer struct{}

func (refreshDoer) Do(req *http.Request) (*http.Response, error) {
	body := `{"value":[]}`
	if strings.HasSuffix(req.URL.Path, "/token") {
		body = `{"access_token":"at","refresh_token":"the-rotated-token","expires_in":3600,"scope":"Calendars.ReadWrite"}`
	}

	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}, nil
}

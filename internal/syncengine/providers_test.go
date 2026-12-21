// SPDX-License-Identifier: Elastic-2.0

package syncengine_test

import (
	"bytes"
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/calendar"
	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/secretbox"
	"github.com/ostendorf-cloud/calbridge/internal/syncengine"
)

// fakeConnector is a Connector by hand. It remembers the access token of each call.
type fakeConnector struct {
	refreshes int
	// tokens are the access tokens the writes and the reads used.
	tokens []string
	// writes counts Create, Update and Delete.
	writes int
}

// writableConnector is a fakeConnector with a CanWrite: it writes with the scope "write".
type writableConnector struct{ *fakeConnector }

func (writableConnector) CanWrite(scopes []string) bool { return slices.Contains(scopes, "write") }

func (f *fakeConnector) AuthCodeURL(string, string) string { return "" }
func (f *fakeConnector) Exchange(context.Context, string, string) (connector.Credential, connector.Account, error) {
	return connector.Credential{}, connector.Account{}, nil
}

func (f *fakeConnector) Refresh(context.Context, connector.Credential) (connector.Credential, error) {
	f.refreshes++
	return connector.Credential{AccessToken: "fresh", RefreshToken: "rotated", Expiry: providerNow.Add(time.Hour)}, nil
}

func (f *fakeConnector) Calendars(context.Context, connector.Credential) ([]connector.Calendar, error) {
	return nil, nil
}

func (f *fakeConnector) Changes(_ context.Context, c connector.Credential, _ string, _ *connector.Cursor, _ time.Time) (connector.Changes, error) {
	f.tokens = append(f.tokens, c.AccessToken.Reveal())
	return connector.Changes{}, nil
}

func (f *fakeConnector) Create(_ context.Context, c connector.Credential, _, _ string, _ connector.Copy) (string, error) {
	f.tokens = append(f.tokens, c.AccessToken.Reveal())
	f.writes++
	return "event", nil
}

func (f *fakeConnector) Update(context.Context, connector.Credential, string, string, string, connector.Copy) error {
	f.writes++
	return nil
}

func (f *fakeConnector) Delete(context.Context, connector.Credential, string, string) error {
	f.writes++
	return nil
}

var providerNow = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

func TestGrantProviders(t *testing.T) {
	e := newDBEnv(t)
	org := e.organization(t)
	var account uuid.UUID
	if err := e.owner.QueryRow(t.Context(), `SELECT owner_account_id FROM organizations WHERE id = $1`, org).Scan(&account); err != nil {
		t.Fatal(err)
	}
	keys, err := secretbox.New("a", map[string][]byte{"a": bytes.Repeat([]byte{1}, secretbox.KeySize)})
	if err != nil {
		t.Fatal(err)
	}
	store := &calendar.Store{Pool: e.store.Pool, Keys: keys, Now: func() time.Time { return providerNow }}
	grantWith := func(provider, id string, expiry time.Duration, scopes []string) uuid.UUID {
		t.Helper()
		g, err := store.CreateGrant(t.Context(), org, account, provider, connector.Account{ID: id}, connector.Credential{
			AccessToken: config.Secret("old-" + id), RefreshToken: "refresh", Expiry: providerNow.Add(expiry), Scopes: scopes,
		})
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	grant := func(provider, id string, expiry time.Duration) uuid.UUID {
		t.Helper()
		return grantWith(provider, id, expiry, nil)
	}
	fake := &fakeConnector{}
	scoped := &fakeConnector{}
	providers := &syncengine.GrantProviders{
		Credentials: store,
		Connectors:  map[string]syncengine.Connector{"google": fake, "microsoft": writableConnector{scoped}},
		Now:         func() time.Time { return providerNow },
	}

	t.Run("a token that is good is used as it is", func(t *testing.T) {
		fake.tokens, fake.refreshes = nil, 0
		p, err := providers.Provider(t.Context(), org, grant("google", "good", time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.ListWindow(t.Context(), "cal", providerNow); err != nil {
			t.Fatal(err)
		}
		if fake.refreshes != 0 || len(fake.tokens) != 1 || fake.tokens[0] != "old-good" {
			t.Errorf("refreshes = %d, tokens = %v", fake.refreshes, fake.tokens)
		}
	})

	// The plain fakeConnector has no CanWrite: a connector without it writes, which the next
	// subtest relies on.
	t.Run("an expiring token is refreshed before the first call and stored", func(t *testing.T) {
		fake.tokens, fake.refreshes, fake.writes = nil, 0, 0
		id := grant("google", "expiring", 4*time.Minute)
		p, err := providers.Provider(t.Context(), org, id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Create(t.Context(), "cal", uuid.NewString(), connector.Copy{}); err != nil {
			t.Fatal(err)
		}
		if fake.writes != 1 {
			t.Errorf("writes = %d, want 1: a connector without CanWrite writes", fake.writes)
		}
		if fake.refreshes != 1 || len(fake.tokens) != 1 || fake.tokens[0] != "fresh" {
			t.Errorf("refreshes = %d, tokens = %v, want one refresh and the fresh token", fake.refreshes, fake.tokens)
		}
		if cred, err := store.Credential(t.Context(), org, id); err != nil || cred.AccessToken.Reveal() != "fresh" {
			t.Errorf("stored = %+v, %v", cred, err)
		}
	})

	t.Run("a grant that needs attention is CodeReauthorize", func(t *testing.T) {
		id := grant("google", "attention", time.Hour)
		if _, err := e.owner.Exec(t.Context(), `UPDATE calendar_grants SET status = 'needs_attention', status_reason = 'reauthorize' WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
		p, err := providers.Provider(t.Context(), org, id)
		if err != nil {
			t.Fatal(err)
		}
		_, err = p.ListWindow(t.Context(), "cal", providerNow)
		if connector.CodeOf(err) != connector.CodeReauthorize {
			t.Errorf("ListWindow = %v, want CodeReauthorize", err)
		}
	})

	t.Run("a grant that is gone is CodeReauthorize", func(t *testing.T) {
		_, err := providers.Provider(t.Context(), org, uuid.New())
		if connector.CodeOf(err) != connector.CodeReauthorize {
			t.Errorf("Provider = %v, want CodeReauthorize", err)
		}
	})

	t.Run("a provider that is not configured is CodeUnavailable", func(t *testing.T) {
		_, err := providers.Provider(t.Context(), org, grant("icloud", "ic", time.Hour))
		if connector.CodeOf(err) != connector.CodeUnavailable {
			t.Errorf("Provider = %v, want CodeUnavailable", err)
		}
	})

	t.Run("a grant without the write scope is read-only", func(t *testing.T) {
		scoped.tokens, scoped.writes = nil, 0
		p, err := providers.Provider(t.Context(), org, grantWith("microsoft", "reader", time.Hour, []string{"read"}))
		if err != nil {
			t.Fatal(err)
		}
		_, err = p.Create(t.Context(), "cal", uuid.NewString(), connector.Copy{})
		if connector.CodeOf(err) != syncengine.CodeWriteNotGranted {
			t.Errorf("Create = %v, want CodeWriteNotGranted", err)
		}
		err = p.Update(t.Context(), "cal", "event", uuid.NewString(), connector.Copy{})
		if connector.CodeOf(err) != syncengine.CodeWriteNotGranted {
			t.Errorf("Update = %v, want CodeWriteNotGranted", err)
		}
		err = p.Delete(t.Context(), "cal", "event")
		if connector.CodeOf(err) != syncengine.CodeWriteNotGranted {
			t.Errorf("Delete = %v, want CodeWriteNotGranted", err)
		}
		if scoped.writes != 0 || len(scoped.tokens) != 0 {
			t.Errorf("writes = %d, tokens = %v, want none", scoped.writes, scoped.tokens)
		}
		if _, err := p.ListWindow(t.Context(), "cal", providerNow); err != nil {
			t.Fatal(err)
		}
		if len(scoped.tokens) != 1 {
			t.Errorf("tokens = %v, want one read", scoped.tokens)
		}
	})

	t.Run("a grant with the write scope writes", func(t *testing.T) {
		scoped.tokens, scoped.writes = nil, 0
		p, err := providers.Provider(t.Context(), org, grantWith("microsoft", "writer", time.Hour, []string{"read", "write"}))
		if err != nil {
			t.Fatal(err)
		}
		id, err := p.Create(t.Context(), "cal", uuid.NewString(), connector.Copy{})
		if err != nil || id != "event" {
			t.Errorf("Create = %q, %v, want event", id, err)
		}
		if scoped.writes != 1 {
			t.Errorf("writes = %d, want 1", scoped.writes)
		}
	})
}

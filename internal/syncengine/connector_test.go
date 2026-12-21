// SPDX-License-Identifier: Elastic-2.0

package syncengine_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/syncengine"
)

// connectorFake is a Reader and a Writer that reject the first access token.
type connectorFake struct {
	good    string
	tokens  []string
	changes connector.Changes
}

func (c *connectorFake) check(cred connector.Credential) error {
	c.tokens = append(c.tokens, cred.AccessToken.Reveal())
	if cred.AccessToken.Reveal() != c.good {
		return &connector.Error{Code: connector.CodeReauthorize}
	}
	return nil
}

func (c *connectorFake) Calendars(context.Context, connector.Credential) ([]connector.Calendar, error) {
	return nil, nil
}

func (c *connectorFake) Changes(_ context.Context, cred connector.Credential, _ string, cursor *connector.Cursor, _ time.Time) (connector.Changes, error) {
	if cursor != nil {
		return connector.Changes{}, errors.New("a window is read in full")
	}
	return c.changes, c.check(cred)
}

func (c *connectorFake) Create(_ context.Context, cred connector.Credential, _, _ string, _ connector.Copy) (string, error) {
	return "new", c.check(cred)
}

func (c *connectorFake) Update(_ context.Context, cred connector.Credential, _, _, _ string, _ connector.Copy) error {
	return c.check(cred)
}

func (c *connectorFake) Delete(_ context.Context, cred connector.Credential, _, _ string) error {
	return c.check(cred)
}

func TestConnectorProviderRefreshesOnceOnReauthorize(t *testing.T) {
	t.Parallel()

	newProvider := func(f *connectorFake, refreshed *int, refresh bool) *syncengine.ConnectorProvider {
		p := &syncengine.ConnectorProvider{
			Reader: f, Writer: f,
			Credential: func(context.Context) (connector.Credential, error) {
				return connector.Credential{AccessToken: "old"}, nil
			},
		}
		if refresh {
			p.Refresh = func(context.Context, connector.Credential) (connector.Credential, error) {
				*refreshed++
				return connector.Credential{AccessToken: "new"}, nil
			}
		}
		return p
	}

	t.Run("a rejected token is renewed and the call repeated", func(t *testing.T) {
		t.Parallel()
		f := &connectorFake{good: "new", changes: connector.Changes{Events: []connector.Event{{ID: "e1"}}}}
		refreshed := 0
		p := newProvider(f, &refreshed, true)
		events, err := p.ListWindow(t.Context(), "cal", epoch)
		if err != nil || len(events) != 1 {
			t.Fatalf("ListWindow = %v, %v", events, err)
		}
		if id, err := p.Create(t.Context(), "cal", "copy", connector.Copy{}); err != nil || id != "new" {
			t.Fatalf("Create = %q, %v", id, err)
		}
		if err := p.Update(t.Context(), "cal", "e", "copy", connector.Copy{}); err != nil {
			t.Fatalf("Update: %v", err)
		}
		if err := p.Delete(t.Context(), "cal", "e"); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		if refreshed != 1 {
			t.Errorf("refreshed %d times, want once: the new token is kept", refreshed)
		}
	})

	t.Run("a token that is rejected twice is a lost grant", func(t *testing.T) {
		t.Parallel()
		f := &connectorFake{good: "never"}
		refreshed := 0
		p := newProvider(f, &refreshed, true)
		err := p.Delete(t.Context(), "cal", "e")
		if connector.CodeOf(err) != connector.CodeReauthorize || refreshed != 1 || len(f.tokens) != 2 {
			t.Errorf("error = %v, refreshed = %d, calls = %v", err, refreshed, f.tokens)
		}
	})

	t.Run("without Refresh the rejection is returned", func(t *testing.T) {
		t.Parallel()
		f := &connectorFake{good: "new"}
		err := newProvider(f, new(int), false).Delete(t.Context(), "cal", "e")
		if connector.CodeOf(err) != connector.CodeReauthorize || len(f.tokens) != 1 {
			t.Errorf("error = %v, calls = %v", err, f.tokens)
		}
	})

	t.Run("a refresh that fails ends the call", func(t *testing.T) {
		t.Parallel()
		f := &connectorFake{good: "new"}
		p := newProvider(f, new(int), true)
		p.Refresh = func(context.Context, connector.Credential) (connector.Credential, error) {
			return connector.Credential{}, &connector.Error{Code: connector.CodeReauthorize}
		}
		if err := p.Delete(t.Context(), "cal", "e"); connector.CodeOf(err) != connector.CodeReauthorize {
			t.Errorf("error = %v", err)
		}
	})
}

func TestConnectorProviderReadOnlyNeverWrites(t *testing.T) {
	t.Parallel()

	f := &connectorFake{good: "old", changes: connector.Changes{Events: []connector.Event{{ID: "e1"}}}}
	p := &syncengine.ConnectorProvider{
		Reader: f, Writer: f, ReadOnly: true,
		Credential: func(context.Context) (connector.Credential, error) {
			return connector.Credential{AccessToken: "old"}, nil
		},
	}
	want := syncengine.CodeWriteNotGranted
	if _, err := p.Create(t.Context(), "cal", "copy", connector.Copy{}); connector.CodeOf(err) != want {
		t.Errorf("Create: code = %q", connector.CodeOf(err))
	}
	if err := p.Update(t.Context(), "cal", "e", "copy", connector.Copy{}); connector.CodeOf(err) != want {
		t.Errorf("Update: code = %q", connector.CodeOf(err))
	}
	if err := p.Delete(t.Context(), "cal", "e"); connector.CodeOf(err) != want {
		t.Errorf("Delete: code = %q", connector.CodeOf(err))
	}
	if len(f.tokens) != 0 {
		t.Errorf("the writer was called %d times", len(f.tokens))
	}
	if events, err := p.ListWindow(t.Context(), "cal", epoch); err != nil || len(events) != 1 {
		t.Errorf("ListWindow = %v, %v: a reader still reads", events, err)
	}
}

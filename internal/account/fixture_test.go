// SPDX-License-Identifier: Elastic-2.0

package account_test

import (
	"bytes"
	"context"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

// fakeGoogle is a connector that revokes and stops channels. It records what it was asked.
type fakeGoogle struct {
	mu        sync.Mutex
	revoked   []string
	stopped   []string
	revokeErr error
}

var (
	_ connector.Revoker = (*fakeGoogle)(nil)
	_ connector.Watcher = (*fakeGoogle)(nil)
)

func (f *fakeGoogle) Revoke(_ context.Context, cred connector.Credential) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revoked = append(f.revoked, cred.RefreshToken.Reveal())
	return f.revokeErr
}

func (f *fakeGoogle) Watch(context.Context, connector.Credential, string, connector.Channel) (connector.WatchResult, error) {
	return connector.WatchResult{}, nil
}

func (f *fakeGoogle) RenewChannel(context.Context, connector.Credential, string, string) (connector.WatchResult, error) {
	return connector.WatchResult{}, connector.ErrNoRenewal
}

func (f *fakeGoogle) StopChannel(_ context.Context, _ connector.Credential, channelID, resourceID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped = append(f.stopped, channelID+"/"+resourceID)
	return nil
}

func (f *fakeGoogle) SetRevokeError(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revokeErr = err
}

func (f *fakeGoogle) Revoked() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.revoked...)
}

func (f *fakeGoogle) Stopped() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.stopped...)
}

// connected holds the IDs of what connect makes.
type connected struct {
	Grant, Source, Target, Connection, Copy, Channel uuid.UUID
}

// connect gives a person a calendar account with two calendars and their sync state, a connection
// between them with a copy, and a push channel. The grant goes through the store, so the credential
// is sealed as in the server: the refresh token is "refresh-" and the name of the person.
func (e *env) connect(t *testing.T, p person) connected {
	t.Helper()
	ctx := t.Context()
	now := e.Time.Now()
	grant, err := e.Calendars.CreateGrant(ctx, p.Org, p.Account, "google",
		connector.Account{ID: "acct-" + p.Name, Email: p.Email},
		connector.Credential{
			AccessToken: config.Secret("access-" + p.Name), RefreshToken: config.Secret("refresh-" + p.Name),
			Expiry: now.Add(365 * day), Scopes: []string{"calendar"},
		})
	if err != nil {
		t.Fatalf("create grant: %v", err)
	}
	c := connected{Grant: grant, Source: uuid.New(), Target: uuid.New(), Connection: uuid.New(), Copy: uuid.New(), Channel: uuid.New()}
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{
			`INSERT INTO calendars (id, organization_id, grant_id, provider_calendar_id, display_name, color, access_role, tracked, created_at)
			VALUES ($1, $3, $4, 'src', 'Work '||$5::text, '#112233', 'owner', true, $6), ($2, $3, $4, 'dst', 'Private '||$5::text, '#445566', 'owner', false, $6)`,
			[]any{c.Source, c.Target, p.Org, grant, p.Name, now},
		},
		{
			`INSERT INTO calendar_sync_state (calendar_id, organization_id, sync_token_ciphertext, sync_token_nonce, sync_token_key_id, last_synced_at, events_in_window)
			VALUES ($1, $3, '\x01', $4, 'a', $5, 3), ($2, $3, NULL, NULL, NULL, NULL, 0)`,
			[]any{c.Source, c.Target, p.Org, bytes.Repeat([]byte{2}, 12), now},
		},
		{
			`INSERT INTO connections (id, organization_id, source_calendar_id, target_calendar_id, level, state, created_by_account_id, created_at, updated_at)
			VALUES ($1, $2, $3, $4, 'title', 'active', $5, $6, $6)`,
			[]any{c.Connection, p.Org, c.Source, c.Target, p.Account, now},
		},
		{
			`INSERT INTO connection_rules (id, organization_id, connection_id, position, match, action, created_at, updated_at)
			VALUES ($1, $2, $3, 0, '{"title_word": "lunch"}', 'skip', $4, $4)`,
			[]any{uuid.New(), p.Org, c.Connection, now},
		},
		{
			`INSERT INTO connection_sync_state (connection_id, organization_id, last_run_at, last_synced_at, last_error_code, last_error_side, created_at, updated_at)
			VALUES ($1, $2, $3, $3, 'unavailable', 'target', $3, $3)`,
			[]any{c.Connection, p.Org, now},
		},
		{
			`INSERT INTO copies (id, organization_id, connection_id, source_instance_key, target_event_id, content_hash, state, created_at, updated_at)
			VALUES ($1, $2, $3, 'evt-1', 'target-1', $4, 'synced', $5, $5)`,
			[]any{c.Copy, p.Org, c.Connection, bytes.Repeat([]byte{3}, 32), now},
		},
		{
			`INSERT INTO push_channels (id, organization_id, calendar_id, provider, provider_resource_id, token_hash, expires_at, renew_at, created_at)
			VALUES ($1, $2, $3, 'google', 'res-1', $4, $5, $5, $6)`,
			[]any{c.Channel, p.Org, c.Source, bytes.Repeat([]byte{4}, 32), now.Add(7 * day), now},
		},
	} {
		if _, err := e.Pool.Exec(ctx, stmt.sql, stmt.args...); err != nil {
			t.Fatalf("fixture: %v", err)
		}
	}
	return c
}

// workerRemovesCopies does what the sync worker does for an ending connection once the target
// events are deleted: it deletes the copies and then the row of the connection.
func (e *env) workerRemovesCopies(t *testing.T, p person) {
	t.Helper()
	if _, err := e.Pool.Exec(t.Context(), `DELETE FROM copies WHERE organization_id = $1`, p.Org); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Pool.Exec(t.Context(), `DELETE FROM connections WHERE organization_id = $1 AND state = 'ending'`, p.Org); err != nil {
		t.Fatal(err)
	}
}

// deleteAndFinish runs both phases with the work of the worker between them.
func (e *env) deleteAndFinish(t *testing.T, p person) {
	t.Helper()
	pending, err := e.Accounts.Delete(t.Context(), p.Account)
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if !pending {
		return
	}
	e.workerRemovesCopies(t, p)
	if err := e.Accounts.FinishDeletions(t.Context()); err != nil {
		t.Fatalf("FinishDeletions: %v", err)
	}
}

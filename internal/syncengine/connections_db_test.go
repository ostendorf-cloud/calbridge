// SPDX-License-Identifier: Elastic-2.0

package syncengine_test

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/projection"
	"github.com/ostendorf-cloud/calbridge/internal/syncengine"
)

// grantWithCalendar makes a grant of the organization and one calendar of it, as the owner. The
// credential is a placeholder: nothing here opens it.
func (e *dbEnv) grantWithCalendar(t *testing.T, org uuid.UUID, provider, providerCalendar string) (grant, calendar uuid.UUID) {
	t.Helper()
	grant, calendar = uuid.New(), uuid.New()
	ctx := t.Context()
	if _, err := e.owner.Exec(ctx, `INSERT INTO calendar_grants (id, organization_id, provider, provider_account_id,
		provider_email, scopes, credential_ciphertext, credential_nonce, credential_key_id, status, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 'a@example.com', '{}', '\x00', '\x000000000000000000000000', 'k', 'ok', now(), now())`,
		grant, org, provider, grant.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.owner.Exec(ctx, `INSERT INTO calendars (id, organization_id, grant_id, provider_calendar_id,
		display_name, color, access_role, tracked, created_at) VALUES ($1, $2, $3, $4, 'C', '', 'owner', true, now())`,
		calendar, org, grant, providerCalendar); err != nil {
		t.Fatal(err)
	}
	return grant, calendar
}

func (e *dbEnv) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := e.owner.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// connectionOf makes an active connection between two calendars.
func (e *dbEnv) connectionOf(t *testing.T, org, source, target uuid.UUID, state string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := e.owner.Exec(t.Context(), `INSERT INTO connections (id, organization_id, source_calendar_id,
		target_calendar_id, level, state, created_at, updated_at) VALUES ($1, $2, $3, $4, 'busy', $5, now(), now())`,
		id, org, source, target, state); err != nil {
		t.Fatal(err)
	}
	return id
}

// connection makes an active connection with a new grant and calendar on each side.
func (e *dbEnv) connection(t *testing.T, org uuid.UUID) uuid.UUID {
	t.Helper()
	_, source := e.grantWithCalendar(t, org, "google", "src")
	_, target := e.grantWithCalendar(t, org, "microsoft", "tgt")
	return e.connectionOf(t, org, source, target, "active")
}

func TestPgConnections(t *testing.T) {
	e := newDBEnv(t)
	org := e.organization(t)
	sourceGrant, source := e.grantWithCalendar(t, org, "google", "source@example.com")
	targetGrant, target := e.grantWithCalendar(t, org, "microsoft", "AAMk-target")
	id := e.connectionOf(t, org, source, target, "paused")
	// The source is the API role: no organization is set, as the engine looks a connection up.
	conns := &syncengine.PgConnections{Pool: e.store.Pool}

	got, err := conns.Connection(t.Context(), id)
	if err != nil {
		t.Fatalf("Connection: %v", err)
	}
	want := syncengine.Connection{
		ID: id, OrganizationID: org, SourceOrganizationID: org, Level: syncengine.LevelBusy, State: syncengine.ConnectionPaused,
		Source: syncengine.Calendar{GrantID: sourceGrant, Provider: "google", ID: "source@example.com"},
		Target: syncengine.Calendar{GrantID: targetGrant, Provider: "microsoft", ID: "AAMk-target"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Connection (-want +got):\n%s", diff)
	}

	e.exec(t, `UPDATE connections SET max_level = 'details' WHERE id = $1`, id)
	e.exec(t, `INSERT INTO connection_rules (id, organization_id, connection_id, position, match, action, created_at, updated_at)
		VALUES ($1, $3, $4, 1, '{"all_day": true}', 'skip', now(), now()), ($2, $3, $4, 0, '{"title_word": "lunch"}', 'details', now(), now())`,
		uuid.New(), uuid.New(), org, id)
	got, err = conns.Connection(t.Context(), id)
	if err != nil {
		t.Fatalf("Connection: %v", err)
	}
	want.MaxLevel = syncengine.LevelDetails
	want.Rules = []projection.Rule{
		{Match: projection.Match{TitleWord: "lunch"}, Action: projection.ActionDetails},
		{Match: projection.Match{AllDay: true}, Action: projection.ActionSkip},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Connection with settings (-want +got):\n%s", diff)
	}

	if _, err := conns.Connection(t.Context(), uuid.New()); !errors.Is(err, syncengine.ErrConnectionNotFound) {
		t.Errorf("an unknown ID = %v, want ErrConnectionNotFound", err)
	}
}

// SPDX-License-Identifier: Elastic-2.0

package account_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/account"
	"github.com/ostendorf-cloud/calbridge/internal/share"
)

func TestExport(t *testing.T) {
	e := newEnv(t)
	w := newWorld(t, e)
	e.signIn(t, w.A)
	if err := e.Shares.End(t.Context(), w.A.Account, w.A.Org, w.Open.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.Shares.Hide(t.Context(), w.A.Account, w.A.Org, w.Open.ID); err != nil {
		t.Fatal(err)
	}
	// More audit entries than one page holds, so the export has to follow the cursor.
	const extra = 2*share.MaxAuditPage + 50
	if _, err := e.Pool.Exec(t.Context(), `
		INSERT INTO audit_events (id, organization_id, actor_account_id, action, subject_type, subject_id, at)
		SELECT gen_random_uuid(), $1, $2, 'share.offered', 'share', gen_random_uuid(), $3::timestamptz + n * interval '1 second'
		FROM generate_series(1, $4) n`, w.A.Org, w.A.Account, start, extra); err != nil {
		t.Fatal(err)
	}
	var wantAudit int
	if err := e.Pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE organization_id = $1`, w.A.Org).Scan(&wantAudit); err != nil {
		t.Fatal(err)
	}
	if wantAudit <= share.MaxAuditPage {
		t.Fatalf("setup: %d entries", wantAudit)
	}

	got, err := e.Accounts.Export(t.Context(), w.A.Account)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	data, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	var decoded account.Export
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("the export is not JSON that reads back: %v", err)
	}

	if got.Format != "calbridge-account-export" || got.Version != 4 || !got.ExportedAt.Equal(e.Time.Now()) {
		t.Errorf("head = %q %d %v", got.Format, got.Version, got.ExportedAt)
	}
	if got.Account.ID != w.A.Account || got.Account.DisplayName != w.A.Name || got.Account.Locale != "en" || got.Account.State != "active" {
		t.Errorf("account = %+v", got.Account)
	}
	if len(got.Organizations) != 1 || got.Organizations[0].ID != w.A.Org || got.Organizations[0].Kind != "personal" || got.Organizations[0].Role != "owner" {
		t.Errorf("organizations = %+v", got.Organizations)
	}
	if len(got.Identities) != 3 || got.Identities[0].Provider != "google" || got.Identities[0].Email != w.A.Email ||
		got.Identities[2].Provider != "passkey" || got.Identities[2].Email != "" {
		t.Errorf("identities = %+v", got.Identities)
	}
	if strings.Contains(string(data), "sub-") || strings.Contains(string(data), "token") {
		t.Errorf("the export holds a subject or a token")
	}
	if len(got.Invitations) != 1 || got.Invitations[0].Email != w.A.Email || got.Invitations[0].UsedAt == nil {
		t.Errorf("invitations = %+v", got.Invitations)
	}
	if len(got.Shares) != 3 {
		t.Fatalf("shares = %+v, want 4", got.Shares)
	}
	byID := map[uuid.UUID]account.ExportShare{}
	for _, s := range got.Shares {
		byID[s.ID] = s
	}
	if s := byID[w.AB.ID]; !s.OfferedByMe || s.ToEmail != w.B.Email || s.OtherName != w.B.Name || s.State != share.StateAccepted || s.AcceptedAt == nil {
		t.Errorf("the share A offered to B = %+v", s)
	}
	if s := byID[w.BA.ID]; s.OfferedByMe || s.ToEmail != "" || s.OtherName != w.B.Name {
		t.Errorf("the share B offered to A = %+v", s)
	}
	if s := byID[w.Open.ID]; !s.OfferedByMe || s.ToEmail != w.C.Email || s.State != share.StateEnded {
		t.Errorf("the open offer = %+v", s)
	}

	if len(got.Audit) != wantAudit {
		t.Errorf("audit = %d entries, want %d", len(got.Audit), wantAudit)
	}
	seen := map[uuid.UUID]bool{}
	for i, entry := range got.Audit {
		if seen[entry.ID] {
			t.Fatalf("entry %v is twice in the export", entry.ID)
		}
		seen[entry.ID] = true
		if i > 0 && got.Audit[i-1].At.Before(entry.At) {
			t.Fatalf("the entries are not newest first at %d", i)
		}
	}

	// Nothing of the other side. The audit rows of B, the account IDs of B and C, and every
	// token hash are out.
	text := string(data)
	rows, err := e.Pool.Query(t.Context(), `SELECT id FROM audit_events WHERE organization_id = ANY($1)`, []uuid.UUID{w.B.Org, w.C.Org})
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(text, id.String()) {
			t.Errorf("the export holds the audit row %v of another side", id)
		}
	}
	for _, other := range []uuid.UUID{w.B.Account, w.C.Account, w.B.Org, w.C.Org} {
		if strings.Contains(text, other.String()) {
			t.Errorf("the export holds the ID %v of another account or organization", other)
		}
	}
	for _, forbidden := range []string{"token_hash", "hash"} {
		if strings.Contains(text, forbidden) {
			t.Errorf("the export holds %q", forbidden)
		}
	}
	if strings.Contains(text, w.C.Name) {
		t.Errorf("the export holds the name of C, who has no share with A")
	}
}

func TestExportOfAnAccountWithoutShares(t *testing.T) {
	e := newEnv(t)
	a := e.person(t, "Alone")
	got, err := e.Accounts.Export(t.Context(), a.Account)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	// An empty list is [], never null.
	for _, part := range []string{`"shares":[]`, `"audit":[]`} {
		if !strings.Contains(string(data), part) {
			t.Errorf("the export lacks %s: %s", part, data)
		}
	}
}

func TestExportOfAStrangerIsNotFound(t *testing.T) {
	e := newEnv(t)
	w := newWorld(t, e)
	for _, id := range []uuid.UUID{uuid.New(), w.A.Org} {
		if _, err := e.Accounts.Export(t.Context(), id); !errors.Is(err, account.ErrNotFound) {
			t.Errorf("Export(%v) = %v, want ErrNotFound", id, err)
		}
	}
	if _, err := e.Accounts.Delete(t.Context(), w.A.Account); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Accounts.Export(t.Context(), w.A.Account); !errors.Is(err, account.ErrNotFound) {
		t.Errorf("Export after the deletion = %v, want ErrNotFound", err)
	}
}

func TestExportIsOneSnapshot(t *testing.T) {
	e := newEnv(t)
	a := e.person(t, "Annika Snapshot")
	b := e.person(t, "Ben Snapshot")
	e.shared(t, a, b)
	got, err := e.Accounts.Export(t.Context(), a.Account)
	if err != nil {
		t.Fatal(err)
	}
	// Every audit entry names a share that the export lists.
	listed := map[uuid.UUID]bool{}
	for _, s := range got.Shares {
		listed[s.ID] = true
	}
	for _, entry := range got.Audit {
		if !listed[entry.SubjectID] {
			t.Errorf("the entry %+v names a share that the export lacks", entry)
		}
	}
}

func TestExportHoldsCalendarAccountsCalendarsAndConnections(t *testing.T) {
	e := newEnv(t)
	w := newWorld(t, e)
	fx := e.connect(t, w.A)
	e.connect(t, w.B)
	if _, err := e.Pool.Exec(t.Context(), `UPDATE calendars SET missing_since=now(),gone_at=now() WHERE id=$1`, fx.Source); err != nil {
		t.Fatal(err)
	}

	got, err := e.Accounts.Export(t.Context(), w.A.Account)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != account.ExportVersion || account.ExportVersion != 4 {
		t.Errorf("version = %d, want 4", got.Version)
	}
	if len(got.CalendarAccounts) != 1 {
		t.Fatalf("calendar accounts = %+v", got.CalendarAccounts)
	}
	if ca := got.CalendarAccounts[0]; ca.ID != fx.Grant || ca.Provider != "google" || ca.Email != w.A.Email ||
		!slices.Equal(ca.Scopes, []string{"calendar"}) || ca.Status != "ok" || ca.Reason != nil {
		t.Errorf("calendar account = %+v", ca)
	}
	if len(got.Calendars) != 2 {
		t.Fatalf("calendars = %+v", got.Calendars)
	}
	byID := map[uuid.UUID]account.ExportCalendar{}
	for _, c := range got.Calendars {
		byID[c.ID] = c
	}
	if c := byID[fx.Source]; c.GoneAt == nil || c.CalendarAccountID != fx.Grant || c.Name != "Work "+w.A.Name || c.Color != "#112233" || c.AccessRole != "owner" || !c.Tracked {
		t.Errorf("source calendar = %+v", c)
	}
	if c := byID[fx.Target]; c.GoneAt != nil || c.CalendarAccountID != fx.Grant || c.Tracked {
		t.Errorf("target calendar = %+v", c)
	}
	if len(got.Connections) != 1 {
		t.Fatalf("connections = %+v", got.Connections)
	}
	if c := got.Connections[0]; c.ID != fx.Connection || c.SourceCalendarID != fx.Source || c.TargetCalendarID != fx.Target || c.Level != "title" || c.State != "active" {
		t.Errorf("connection = %+v", c)
	}
	if c := got.Connections[0]; len(c.Rules) != 1 || c.Rules[0].Action != "skip" || !strings.Contains(string(c.Rules[0].Match), "lunch") ||
		c.MaxLevel != nil || c.LastRunAt == nil || c.LastSyncedAt == nil || c.LastErrorCode == nil || *c.LastErrorCode != "unavailable" {
		t.Errorf("settings and run state of the connection = %+v", c)
	}

	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, secret := range []string{
		"refresh-" + w.A.Name, "access-" + w.A.Name, "acct-" + w.A.Name, "provider_account_id", "credential", "ciphertext", "nonce", "sync_token",
		fx.Copy.String(), "evt-1", "target-1", fx.Channel.String(), "res-1",
	} {
		if strings.Contains(text, secret) {
			t.Errorf("the export holds %q", secret)
		}
	}
}

func TestExportOfAnAccountWithoutCalendarsHasEmptyLists(t *testing.T) {
	e := newEnv(t)
	a := e.person(t, "Alone Again")
	got, err := e.Accounts.Export(t.Context(), a.Account)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(got)
	for _, part := range []string{`"calendar_accounts":[]`, `"calendars":[]`, `"connections":[]`} {
		if !strings.Contains(string(data), part) {
			t.Errorf("the export lacks %s", part)
		}
	}
}

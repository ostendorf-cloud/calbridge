// SPDX-License-Identifier: Elastic-2.0

package account_test

import (
	"encoding/json"
	"errors"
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

	if got.Format != "calbridge-account-export" || got.Version != 1 || !got.ExportedAt.Equal(e.Time.Now()) {
		t.Errorf("head = %q %d %v", got.Format, got.Version, got.ExportedAt)
	}
	if got.Account.ID != w.A.Account || got.Account.DisplayName != w.A.Name || got.Account.Locale != "en" || got.Account.State != "active" {
		t.Errorf("account = %+v", got.Account)
	}
	if len(got.Organizations) != 1 || got.Organizations[0].ID != w.A.Org || got.Organizations[0].Kind != "personal" || got.Organizations[0].Role != "owner" {
		t.Errorf("organizations = %+v", got.Organizations)
	}
	if len(got.Identities) != 2 || got.Identities[0].Provider != "google" || got.Identities[0].Email != w.A.Email {
		t.Errorf("identities = %+v", got.Identities)
	}
	if strings.Contains(string(data), "sub-") || strings.Contains(string(data), "token") {
		t.Errorf("the export holds a subject or a token")
	}
	if len(got.Invitations) != 1 || got.Invitations[0].Email != w.A.Email || got.Invitations[0].UsedAt == nil {
		t.Errorf("invitations = %+v", got.Invitations)
	}
	if len(got.Shares) != 3 {
		t.Fatalf("shares = %+v, want 3", got.Shares)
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
	if s := byID[w.Open.ID]; !s.OfferedByMe || s.ToEmail != w.C.Email || s.State != share.StateProposed {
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
	if err := e.Accounts.Delete(t.Context(), w.A.Account); err != nil {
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

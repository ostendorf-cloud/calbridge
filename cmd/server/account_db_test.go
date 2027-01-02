// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/account"
	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest/legacy"
	"github.com/ostendorf-cloud/calbridge/internal/mail/mailtest"
	"github.com/ostendorf-cloud/calbridge/internal/share"
)

// TestAccountAgainstTheStore has two accounts with a share. It exports one, deletes it and
// reads the audit trail of the other.
func TestAccountAgainstTheStore(t *testing.T) {
	url := dbtest.NewMigrated(t)
	// The services run as the API role, which row-level security binds, as in production.
	pool, err := pgxpool.New(t.Context(), dbtest.APIURL(url))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	ctx := t.Context()

	rec := &mailtest.Recorder{}
	shares := &share.Service{
		Pool: pool, Mail: rec, AppURL: "https://app.example.org",
		Limits: config.ShareLimits{MaxOpenOffers: 10, MaxAccepted: 10, MaxOffersPerDay: 10, OfferTTL: 24 * time.Hour},
	}

	type person struct{ account, org uuid.UUID }
	redeem := func(name string) person {
		email := strings.ToLower(name) + "@example.org"
		r, err := legacy.Owner(ctx, pool, time.Now().UTC(), email, name, "")
		if err != nil {
			t.Fatal(err)
		}
		return person{r.AccountID, r.OrganizationID}
	}
	anna, ben := redeem("Anna"), redeem("Ben")
	if _, err := shares.Offer(ctx, anna.account, anna.org, "ben@example.org", share.LevelTitle); err != nil {
		t.Fatal(err)
	}
	link := rec.Messages()[0].Text
	token := link[strings.LastIndex(link, "#")+1:]
	token = strings.Fields(token)[0]
	if _, err := shares.Accept(ctx, ben.account, token); err != nil {
		t.Fatal(err)
	}

	svc := &account.Service{Pool: pool}
	var out bytes.Buffer
	if err := runAccount(ctx, svc, []string{"export", anna.account.String()}, &out); err != nil {
		t.Fatalf("export: %v", err)
	}
	var exported account.Export
	if err := json.Unmarshal(out.Bytes(), &exported); err != nil {
		t.Fatalf("the output is not JSON: %v\n%s", err, out.String())
	}
	if exported.Account.ID != anna.account || exported.Account.DisplayName != "Anna" || len(exported.Shares) != 1 || len(exported.Audit) != 2 || len(exported.Invitations) != 1 {
		t.Errorf("export = %+v", exported)
	}
	if strings.Contains(out.String(), ben.account.String()) || strings.Contains(out.String(), "token_hash") {
		t.Errorf("the export holds data of the other side:\n%s", out.String())
	}

	out.Reset()
	if err := runAccount(ctx, svc, []string{"delete", anna.account.String()}, &out); err == nil || !errors.As(err, new(usageError)) {
		t.Fatalf("delete without --yes = %v, want a usage error", err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM accounts WHERE id = $1`, anna.account).Scan(&n); err != nil || n != 1 {
		t.Fatalf("the account is gone without --yes: %d, %v", n, err)
	}

	if err := runAccount(ctx, svc, []string{"delete", anna.account.String(), "--yes"}, &out); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if want := "deleted " + anna.account.String() + "\n"; out.String() != want {
		t.Errorf("output = %q, want %q", out.String(), want)
	}
	if err := runAccount(ctx, svc, []string{"delete", anna.account.String(), "--yes"}, &out); err == nil || !strings.Contains(err.Error(), "no account with this ID") {
		t.Errorf("second delete = %v", err)
	}
	if err := runAccount(ctx, svc, []string{"export", anna.account.String()}, &out); err == nil || !strings.Contains(err.Error(), "no account with this ID") {
		t.Errorf("export after the deletion = %v", err)
	}

	page, err := shares.Audit(ctx, ben.account, ben.org, nil, share.MaxAuditPage)
	if err != nil {
		t.Fatal(err)
	}
	var ended int
	for _, entry := range page.Entries {
		if entry.Action == share.ActionEnded {
			ended++
			if entry.ActorAccountID != nil || entry.OtherName != "" {
				t.Errorf("the end shows the actor or the name: %+v", entry)
			}
		}
	}
	if ended != 1 {
		t.Errorf("Ben has %d share.ended entries, want 1", ended)
	}
}

// TestAccountDeleteLogsToStandardError runs the whole command on an imported account.
func TestAccountDeleteLogsToStandardError(t *testing.T) {
	url := dbtest.NewMigrated(t)
	pool, err := pgxpool.New(t.Context(), dbtest.APIURL(url))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	owner, err := legacy.Owner(t.Context(), pool, time.Now().UTC(), "anna@example.org", "Anna", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ImportAccounts(t.Context(), url, "", slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	setDatabase(t, url, "0s")

	var stdout, stderr bytes.Buffer
	if code := run([]string{"account", "delete", owner.AccountID.String(), "--yes"}, &stdout, &stderr); code != 0 {
		t.Fatalf("code = %d, stderr: %s", code, stderr.String())
	}
	if want := "deleted " + owner.AccountID.String() + "\n"; stdout.String() != want {
		t.Errorf("stdout = %q, want %q", stdout.String(), want)
	}
	counts := map[string]int{}
	for _, line := range logLines(t, &stderr) {
		switch line.Msg {
		case "operator requested account deletion", "account deleted":
			counts[line.Msg]++
			if line.AccountID != owner.AccountID.String() {
				t.Errorf("%s: account_id = %q, want %q", line.Msg, line.AccountID, owner.AccountID)
			}
		}
	}
	want := map[string]int{"operator requested account deletion": 1, "account deleted": 1}
	if diff := cmp.Diff(want, counts); diff != "" {
		t.Errorf("lines on stderr (-want +got):\n%s", diff)
	}
}

// SPDX-License-Identifier: Elastic-2.0

package account_test

import (
	"testing"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
	"github.com/ostendorf-cloud/calbridge/internal/httpserver"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
)

func TestEraseSharedAndApplicationData(t *testing.T) {
	e := newEnv(t)
	person := e.person(t, "Owner Unique")
	ctx := t.Context()
	token := dbtest.Session(t, e.Accounts.Pool, person.Account, person.Email)
	const origin = "https://app.example.org"
	svc, err := signin.New(ctx, e.Accounts.Pool, e.Accounts.Pool, config.Config{AppURL: origin, AllowedOrigins: []string{origin}}, httpserver.AccountLimits(20))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.Pool.Exec(ctx, `INSERT INTO accounts_go.account_profiles(id,account_id,display_name,picture,picture_version,created_at,updated_at)
 VALUES(uuidv7(),$1,$2,decode('FFD8FFD9','hex'),uuidv7(),now(),now())`, person.Account, person.Name); err != nil {
		t.Fatal(err)
	}
	if rows := e.rowsOf(t, person); rows["accounts_go.account_profiles.account_id"] != 1 {
		t.Fatal("missing shared profile")
	}
	if _, err = svc.Authenticate(ctx, token.Value); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = svc.Shared.DeleteAccountAsOperator(ctx, person.Account); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = svc.Authenticate(ctx, token.Value); err == nil {
		t.Fatal("session survived acceptance")
	}
	for range 2 {
		if err = svc.Shared.RunPendingDeletions(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if rows := e.rowsOf(t, person); len(rows) != 0 {
		t.Errorf("foreign keys remaining: %v", rows)
	}
	for _, needle := range []string{person.Name, person.Email} {
		if tables := e.tablesHolding(t, needle); len(tables) != 0 {
			t.Errorf("personal data remaining in %v", tables)
		}
	}
}

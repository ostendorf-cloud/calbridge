// SPDX-License-Identifier: Elastic-2.0

package account_test

import (
	"context"
	"net/http/httptest"
	"testing"

	accounts "github.com/ostendorf-cloud/accounts-go"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
	"github.com/ostendorf-cloud/calbridge/internal/httpserver"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
)

func TestEraseSharedAndApplicationData(t *testing.T) {
	e := newEnv(t)
	person := e.person(t, "Owner Unique")
	ctx := t.Context()
	token, _ := e.sharedSession(t, person)
	const origin = "https://app.example.org"
	svc, err := signin.New(ctx, e.Accounts.Pool, e.Accounts.Pool, config.Config{AppURL: origin, AllowedOrigins: []string{origin}}, httpserver.AccountLimits(20), nil)
	if err != nil {
		t.Fatal(err)
	}
	if rows := e.rowsOf(t, person); rows["accounts_go.account_profiles.account_id"] != 1 {
		t.Fatal("missing shared profile")
	}
	if _, err = svc.Authenticate(ctx, token); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = svc.Shared.DeleteAccountAsOperator(ctx, person.Account); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = svc.Authenticate(ctx, token); err == nil {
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

type deletionInbox struct {
	confirmation, deletion string
}

func (in *deletionInbox) Send(_ context.Context, m accounts.Message) error {
	if m.Purpose == accounts.Confirmation {
		in.confirmation = m.Token
	}
	if m.Purpose == accounts.DeletionConfirmation {
		in.deletion = m.Token
	}
	return nil
}

// sharedSession models a migrated account with a profile and a linked identity.
func (e *env) sharedSession(t *testing.T, p person) (string, string) {
	t.Helper()
	ctx := t.Context()
	cookie := dbtest.Session(t, e.Accounts.Pool, p.Account, p.Email)
	req := httptest.NewRequestWithContext(ctx, "POST", "/", nil)
	dbtest.AddSession(req, cookie)
	if _, err := e.Pool.Exec(ctx, `INSERT INTO accounts_go.account_profiles(id,account_id,display_name,picture,picture_version,created_at,updated_at)
 VALUES(uuidv7(),$1,$2,decode('FFD8FFD9','hex'),uuidv7(),now(),now())`, p.Account, p.Name); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Pool.Exec(ctx, `INSERT INTO accounts_go.oidc_identities(issuer,subject,account_id,created_at)
 VALUES('https://issuer.example.org',$1,$2,now())`, p.Email, p.Account); err != nil {
		t.Fatal(err)
	}
	return cookie.Value, req.Header.Get("X-CSRF-Token")
}

func (e *env) deleteShared(t *testing.T, p person, path string) {
	t.Helper()
	ctx := t.Context()
	const origin = "https://app.example.org"
	svc, err := signin.New(ctx, e.Accounts.Pool, e.Accounts.Pool, config.Config{AppURL: origin, AllowedOrigins: []string{origin}}, httpserver.AccountLimits(20), nil)
	if err != nil {
		t.Fatal(err)
	}
	in := &deletionInbox{}
	shared, err := svc.Shared.WithMail(accounts.MailConfig{Mail: in, Submit: func(work func(context.Context)) bool { work(ctx); return true }})
	if err != nil {
		t.Fatal(err)
	}
	token, csrf := e.sharedSession(t, p)
	confirm := func(token, csrf string, proof accounts.DeletionProof) {
		t.Helper()
		outcome, err := shared.DeleteAccount(ctx, token, csrf, proof)
		if err != nil || outcome != accounts.DeletionPending || in.deletion == "" {
			t.Fatalf("request deletion = %v, %v", outcome, err)
		}
		if err := shared.ConfirmAccountDeletion(ctx, in.deletion); err != nil {
			t.Fatal(err)
		}
	}
	if path != "operator" {
		if err := shared.RequestEmailConfirmation(ctx, token, csrf); err != nil {
			t.Fatal(err)
		}
		if err := shared.ConfirmEmail(ctx, in.confirmation); err != nil {
			t.Fatal(err)
		}
	}
	switch path {
	case "confirmation":
		const password = "example password"
		if err := shared.ChangePassword(ctx, token, csrf, password, accounts.CredentialProof{}); err != nil {
			t.Fatal(err)
		}
		login, err := shared.Login(ctx, p.Email, password)
		if err != nil {
			t.Fatal(err)
		}
		confirm(login.Token, login.CSRF, accounts.DeletionProof{Password: password})
	case "recent sign-in":
		// The linked organization is no provider of this service, so it cannot prove anything.
		confirm(token, csrf, accounts.DeletionProof{})
	case "operator":
		if err := shared.DeleteAccountAsOperator(ctx, p.Account); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("unknown deletion path")
	}
	if err := shared.RunPendingDeletions(ctx); err != nil {
		t.Fatal(err)
	}
	e.workerRemovesCopies(t, p)
	if err := e.Accounts.FinishDeletions(ctx); err != nil {
		t.Fatal(err)
	}
	if err := shared.RunPendingDeletions(ctx); err != nil {
		t.Fatal(err)
	}
}

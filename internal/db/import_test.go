// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
)

func TestAccountCutover(t *testing.T) {
	ctx := t.Context()
	url := dbtest.NewMigrated(t)
	conn := connect(t, url)
	var id uuid.UUID
	if err := conn.QueryRow(ctx, `INSERT INTO public.accounts (id,display_name,state,created_at,updated_at)
 VALUES (uuidv7(),'Example','active',now(),now()) RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := db.ImportAccounts(ctx, url, ""); err == nil || !strings.Contains(err.Error(), id.String()) {
		t.Fatalf("missing invitation: %v", err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO public.invitations (id,token_hash,email,expires_at,used_at,used_by_account_id,created_at,updated_at)
 VALUES(uuidv7(),sha256(uuid_send(uuidv7())),'owner@example.org',now()+interval '1 day',now(),$1,now(),now())`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO public.identities (id,account_id,provider,subject,email,created_at,last_used_at)
 VALUES(uuidv7(),$1,'microsoft','original','owner@example.org',now(),now())`, id); err != nil {
		t.Fatal(err)
	}
	if err := db.ImportAccounts(ctx, url, ""); err == nil {
		t.Fatal("import without original client succeeded")
	}
	for range 2 {
		if err := db.ImportAccounts(ctx, url, "client"); err != nil {
			t.Fatal(err)
		}
	}
	api := connect(t, dbtest.APIURL(url))
	var ok bool
	if err := api.QueryRow(ctx, `SELECT complete AND EXISTS (
 SELECT FROM accounts_go.accounts a JOIN accounts_go.microsoft_identity_imports i ON a.id=i.account_id
 JOIN accounts_go.account_profiles p ON a.id=p.account_id
 WHERE a.id=$1 AND a.email_key='owner@example.org' AND a.email_verified_at IS NULL
 AND a.password_hash IS NULL AND p.display_name='Example' AND i.client_id='client'
 AND i.subject='original' AND i.issuer IS NULL) FROM public.account_import_complete`, id).Scan(&ok); err != nil || !ok {
		t.Fatalf("reconciliation = %t, %v", ok, err)
	}
}

func TestOnlyNewInstallationsOpenAutomatically(t *testing.T) {
	for _, fresh := range []bool{false, true} {
		url := dbtest.New(t)
		ctx := t.Context()
		if !fresh {
			if err := db.Migrate(ctx, url, slog.Default()); err != nil {
				t.Fatal(err)
			}
		}
		for range 2 {
			if err := db.Install(ctx, url, slog.Default()); err != nil {
				t.Fatal(err)
			}
		}
		var initialized bool
		if err := connect(t, url).QueryRow(ctx, "SELECT to_regclass('public.account_import_complete') IS NOT NULL").Scan(&initialized); err != nil || initialized != fresh {
			t.Fatalf("fresh %t initialized %t: %v", fresh, initialized, err)
		}
	}
}

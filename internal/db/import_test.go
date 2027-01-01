// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest/legacy"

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

// The previous API role can still create owners after preparation. Import
// only after its last write, including a deletion already in progress.
func TestPreparedDatabaseImport(t *testing.T) {
	ctx := t.Context()
	url := dbtest.NewMigrated(t)
	api, err := pgxpool.New(ctx, dbtest.APIURL(url))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(api.Close)
	for _, provider := range []string{"google", "apple"} {
		owner, err := legacy.Owner(ctx, api, time.Now().UTC(), provider+"@example.org", provider, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = api.Exec(ctx, `INSERT INTO public.identities(id,account_id,provider,subject,email,created_at,last_used_at)
 VALUES(uuidv7(),$1,$2,'original','owner@example.org',now(),now())`, owner.AccountID, provider); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = api.Exec(ctx, `UPDATE public.accounts SET state=CASE WHEN display_name='google' THEN 'disabled' ELSE 'deleting' END,
 deletion_requested_at=CASE WHEN display_name='apple' THEN now()-interval '2 days' END`); err != nil {
		t.Fatal(err)
	}
	conn := connect(t, url)
	var ok bool
	if err = conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM public.accounts)=2 AND (SELECT count(*) FROM public.identities)=2 AND NOT EXISTS(SELECT FROM accounts_go.accounts)`).Scan(&ok); err != nil || !ok {
		t.Fatalf("prepared counts: %v", err)
	}
	if err = db.ImportAccounts(ctx, url, ""); err != nil {
		t.Fatal(err)
	}
	if err = conn.QueryRow(ctx, `SELECT count(*)=2 AND count(*) FILTER(WHERE a.state='disabled' AND s.deleted_at IS NULL AND o.issuer='https://accounts.google.com')=1
 AND count(*) FILTER(WHERE a.state='deleting' AND s.deleted_at=a.deletion_requested_at AND d.requested_at=s.deleted_at AND o.issuer='https://appleid.apple.com')=1
 FROM public.accounts a JOIN accounts_go.accounts s ON s.id=a.id
 JOIN accounts_go.oidc_identities o ON o.account_id=s.id AND o.subject='original'
 LEFT JOIN accounts_go.account_deletions d ON d.account_id=s.id`).Scan(&ok); err != nil || !ok {
		t.Fatalf("owner or credential mismatch: %v", err)
	}
}

func TestRejectedImportLeavesNoRows(t *testing.T) {
	for _, tc := range []struct{ name, statement, reason string }{
		{"duplicate", `UPDATE public.invitations SET email='same@example.org'`, "invalid invitation mapping"},
		{"credential", `WITH method AS (
 INSERT INTO public.identities(id,account_id,provider,subject,email,created_at,last_used_at)
 SELECT uuidv7(),id,'passkey','!','',now(),now() FROM public.accounts WHERE display_name='first' RETURNING id)
 INSERT INTO public.passkey_credentials(identity_id,public_key,sign_count,aaguid,backup_eligible,backup_state,attestation_type,created_at,updated_at)
 SELECT id,uuid_send(uuidv7()),1,uuid_send(uuidv7()),false,false,'none',now(),now() FROM method`, "invalid credentials"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			url := dbtest.NewMigrated(t)
			api, err := pgxpool.New(ctx, dbtest.APIURL(url))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(api.Close)
			for _, name := range []string{"first", "second"} {
				if _, err := legacy.Owner(ctx, api, time.Now().UTC(), name+"@example.org", name, ""); err != nil {
					t.Fatal(err)
				}
			}
			if _, err = api.Exec(ctx, tc.statement); err != nil {
				t.Fatal(err)
			}
			if err = db.ImportAccounts(ctx, url, ""); err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("import: %v", err)
			}
			var ok bool
			if err = api.QueryRow(ctx, `SELECT (SELECT count(*) FROM public.accounts)=2 AND (SELECT count(*) FROM public.invitations)=2
 AND NOT EXISTS(SELECT FROM accounts_go.accounts) AND NOT EXISTS(SELECT FROM accounts_go.account_profiles)
 AND NOT EXISTS(SELECT FROM accounts_go.passkey_credentials) AND to_regclass('public.account_import_complete') IS NULL`).Scan(&ok); err != nil || !ok {
				t.Fatalf("partial import: %v", err)
			}
		})
	}
}

func TestMobileTableGrants(t *testing.T) {
	t.Parallel()
	conn := connect(t, dbtest.NewMigrated(t))
	var ok bool
	err := conn.QueryRow(t.Context(), `SELECT bool_and(
 has_table_privilege('calbridge_api','accounts_go.mobile_authorizations',p) = (p <> 'UPDATE')
 AND has_table_privilege('calbridge_api','accounts_go.mobile_tokens',p))
 FROM unnest(ARRAY['SELECT','INSERT','UPDATE','DELETE']) p`).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("mobile grants = %v, error %v", ok, err)
	}
}

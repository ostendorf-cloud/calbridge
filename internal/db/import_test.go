// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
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
	if err := db.ImportAccounts(ctx, url, "", slog.New(slog.DiscardHandler)); err == nil || !strings.Contains(err.Error(), id.String()) {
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
	if err := db.ImportAccounts(ctx, url, "", slog.New(slog.DiscardHandler)); err == nil {
		t.Fatal("import without original client succeeded")
	}
	for range 2 {
		if err := db.ImportAccounts(ctx, url, "client", slog.New(slog.DiscardHandler)); err != nil {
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

// summary is the last log line of a step: its message and its count.
type summary struct {
	Msg     string `json:"msg"`
	Applied int    `json:"applied"`
}

// summaries returns the log lines that report a finished step, in their order.
func summaries(t *testing.T, logs *bytes.Buffer) []summary {
	t.Helper()
	var out []summary
	for line := range strings.Lines(logs.String()) {
		var s summary
		if err := json.Unmarshal([]byte(line), &s); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		if s.Msg == "account import done" || s.Msg == "migrations done" {
			out = append(out, s)
		}
	}
	return out
}

// install runs Install and returns its summaries.
func install(t *testing.T, url string) ([]summary, error) {
	t.Helper()
	var logs bytes.Buffer
	err := db.Install(t.Context(), url, slog.New(slog.NewJSONHandler(&logs, nil)))
	return summaries(t, &logs), err
}

// importAccounts runs ImportAccounts without a Microsoft client and returns its summaries.
func importAccounts(t *testing.T, url string) []summary {
	t.Helper()
	var logs bytes.Buffer
	if err := db.ImportAccounts(t.Context(), url, "", slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("ImportAccounts: %v", err)
	}
	return summaries(t, &logs)
}

// checkImported fails unless the API role sees a complete import that ran once.
func checkImported(t *testing.T, url string) {
	t.Helper()
	var complete bool
	if err := connect(t, dbtest.APIURL(url)).QueryRow(t.Context(), "SELECT complete FROM public.account_import_complete").Scan(&complete); err != nil || !complete {
		t.Fatalf("complete = %v, error %v", complete, err)
	}
	var applied int
	if err := connect(t, url).QueryRow(t.Context(), "SELECT count(*) FROM public.goose_db_version WHERE version_id = 20261229110600 AND is_applied").Scan(&applied); err != nil || applied != 1 {
		t.Fatalf("the import is recorded %d times, error %v", applied, err)
	}
}

func TestInstallCompletesTheImportWithoutAccounts(t *testing.T) {
	for _, tc := range []struct {
		name     string
		prepared bool
	}{{"fresh", false}, {"interrupted before the import", true}} {
		t.Run(tc.name, func(t *testing.T) {
			url := dbtest.New(t)
			public := len(newProvider(t, url).ListSources())
			if tc.prepared {
				if err := db.Migrate(t.Context(), url, slog.New(slog.DiscardHandler)); err != nil {
					t.Fatal(err)
				}
				public = 0
			}
			got, err := install(t, url)
			if err != nil {
				t.Fatalf("Install: %v", err)
			}
			if want := []summary{{"account import done", 1}, {"migrations done", public}}; !slices.Equal(got, want) {
				t.Errorf("summaries = %v, want %v", got, want)
			}
			checkImported(t, url)

			got, err = install(t, url)
			if err != nil {
				t.Fatalf("second Install: %v", err)
			}
			if want := []summary{{"migrations done", 0}}; !slices.Equal(got, want) {
				t.Errorf("summaries of the second run = %v, want %v", got, want)
			}
			checkImported(t, url)
		})
	}
}

func TestInstallLeavesExistingDataToTheOperator(t *testing.T) {
	for _, tc := range []struct {
		name     string
		accounts int
		seed     func(t *testing.T, url string)
	}{
		{"owner", 1, func(t *testing.T, url string) {
			t.Helper()
			api, err := pgxpool.New(t.Context(), dbtest.APIURL(url))
			if err != nil {
				t.Fatal(err)
			}
			defer api.Close()
			if _, err := legacy.Owner(t.Context(), api, time.Now().UTC(), "owner@example.org", "Owner", ""); err != nil {
				t.Fatal(err)
			}
		}},
		{"open invitation", 0, func(t *testing.T, url string) {
			t.Helper()
			if _, err := connect(t, url).Exec(t.Context(), `INSERT INTO public.invitations (id,token_hash,email,expires_at,created_at,updated_at)
 VALUES(uuidv7(),sha256(uuid_send(uuidv7())),'open@example.org',now()+interval '1 day',now(),now())`); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			url := dbtest.New(t)
			// The state before the shared accounts: the public tables alone.
			if _, err := newProvider(t, url).Up(ctx); err != nil {
				t.Fatal(err)
			}
			tc.seed(t, url)
			conn := connect(t, url)

			for range 2 {
				got, err := install(t, url)
				if !errors.Is(err, db.ErrImportIncomplete) || len(got) != 0 {
					t.Fatalf("Install = %v with the summaries %v, want ErrImportIncomplete and none", err, got)
				}
			}
			var accounts, invitations, revoked int
			var prepared, imported bool
			if err := conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM public.accounts), (SELECT count(*) FROM public.invitations),
 (SELECT count(*) FROM public.invitations WHERE revoked_at IS NOT NULL),
 to_regclass('accounts_go.accounts') IS NOT NULL,
 to_regclass('public.account_import_complete') IS NOT NULL
 OR EXISTS(SELECT FROM public.goose_db_version WHERE version_id = 20261229110600)`).Scan(&accounts, &invitations, &revoked, &prepared, &imported); err != nil {
				t.Fatal(err)
			}
			if accounts != tc.accounts || invitations != 1 || revoked != 0 || !prepared || imported {
				t.Fatalf("accounts %d, invitations %d, revoked %d, prepared %v, imported %v", accounts, invitations, revoked, prepared, imported)
			}

			for _, applied := range []int{1, 0} {
				if got, want := importAccounts(t, url), []summary{{"account import done", applied}}; !slices.Equal(got, want) {
					t.Errorf("summaries of the import = %v, want %v", got, want)
				}
			}
			got, err := install(t, url)
			if want := []summary{{"migrations done", 0}}; err != nil || !slices.Equal(got, want) {
				t.Errorf("Install after the import = %v, %v, want %v", got, err, want)
			}
			checkImported(t, url)
			var shared int
			if err := conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM public.accounts), (SELECT count(*) FROM accounts_go.accounts)`).Scan(&accounts, &shared); err != nil || accounts != tc.accounts || shared != tc.accounts {
				t.Errorf("accounts %d, imported accounts %d, error %v, want %d", accounts, shared, err, tc.accounts)
			}
		})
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
	if err = db.ImportAccounts(ctx, url, "", slog.New(slog.DiscardHandler)); err != nil {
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
			if err = db.ImportAccounts(ctx, url, "", slog.New(slog.DiscardHandler)); err == nil || !strings.Contains(err.Error(), tc.reason) {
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

// Disabling an account clears the challenges, so a missing grant would stop every deletion.
func TestEmailPasskeyTableGrants(t *testing.T) {
	t.Parallel()
	api := connect(t, dbtest.APIURL(dbtest.NewMigrated(t)))
	for _, tc := range []struct{ table, want string }{
		{"email_passkey_challenges", "DELETE,INSERT,SELECT,UPDATE"},
		{"email_passkey_codes", "DELETE,INSERT,SELECT,UPDATE"},
		{"email_passkey_policies", "DELETE,INSERT,SELECT"},
		{"email_passkey_selections", "DELETE,INSERT,SELECT"},
	} {
		var got string
		if err := api.QueryRow(t.Context(), `SELECT coalesce(string_agg(p, ',' ORDER BY p), '')
 FROM unnest(ARRAY['DELETE','INSERT','REFERENCES','SELECT','TRIGGER','TRUNCATE','UPDATE']) p
 WHERE has_table_privilege('accounts_go.' || $1::text, p)`, tc.table).Scan(&got); err != nil || got != tc.want {
			t.Errorf("%s: privileges %q, want %q, error %v", tc.table, got, tc.want, err)
		}
	}
}

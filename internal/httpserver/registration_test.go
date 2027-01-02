// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	accounts "github.com/ostendorf-cloud/accounts-go"

	"github.com/ostendorf-cloud/calbridge/internal/account"
	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/calendar"
	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/httpserver"
	"github.com/ostendorf-cloud/calbridge/internal/secretbox"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
)

type testInbox struct{ confirmation, deletion, signIn string }

func (in *testInbox) Send(_ context.Context, m accounts.Message) error {
	if m.Purpose == accounts.DeletionConfirmation {
		in.deletion = m.Token
	}
	if m.Purpose == accounts.InvitationConfirmation {
		in.confirmation = m.Token
	}
	if m.Purpose == accounts.EmailSignIn {
		in.signIn = m.Token
	}
	return nil
}

func confirmedInvitation(t *testing.T) (*authEnv, string, string, string) {
	t.Helper()
	return invitationWithInbox(t, &testInbox{})
}

func invitationWithInbox(t *testing.T, in *testInbox) (*authEnv, string, string, string) {
	t.Helper()
	e := newAuthEnv(t, func(o *httpserver.Options) {
		svc, err := o.SignIn.Shared.WithMail(accounts.MailConfig{Mail: in, Submit: func(work func(context.Context)) bool { work(t.Context()); return true }})
		if err != nil {
			t.Fatal(err)
		}
		o.SignIn.Shared = svc
	})
	email := "first@example.org"
	result, err := e.service.Shared.CreateServerInvitation(t.Context(), accounts.InvitationInput{Delivery: "link", Email: &email, ExpiresAt: time.Now().UTC().Add(time.Hour), Inviter: "calbridge", Purpose: "calbridge", Payload: []byte(`{"note":"test"}`)})
	if err != nil {
		t.Fatal(err)
	}
	_, token, _ := strings.Cut(*result.Link, "#")
	if err := e.service.Shared.RequestInvitationConfirmation(t.Context(), token, "en"); err != nil || in.confirmation == "" {
		t.Fatalf("confirmation: %v", err)
	}
	return e, token, in.confirmation, result.Invitation.Id.String()
}

func TestOperatorInvitationAndProfileExport(t *testing.T) {
	e, token, confirmation, _ := confirmedInvitation(t)
	body := []byte(signupBody(token, confirmation))
	registered := e.sharedWrite(t, "POST", "accounts", body, nil, nil, 201)
	session := cookieNamed(registered, httpserver.SessionCookie)
	if session == nil {
		t.Fatal("no session")
	}
	me := decode[gen.Me](t, e.req("GET", "/v1/me", nil, session))
	if _, err := e.owner(t).Exec(t.Context(), `INSERT INTO accounts_go.account_profiles(id,account_id,display_name,picture,picture_version,created_at,updated_at)
 VALUES(uuidv7(),$1,'First',decode('FFD8FFD9','hex'),uuidv7(),now(),now()) ON CONFLICT(account_id) DO UPDATE SET display_name=excluded.display_name,picture=excluded.picture,picture_version=excluded.picture_version`, me.Id); err != nil {
		t.Fatal(err)
	}
	download := e.req("GET", "/v1/me/export", nil, session)
	got := decode[account.Export](t, download)
	if got.Version != 4 || got.Account.ID != me.Id || got.Account.DisplayName != "First" || got.Account.PictureMediaType != "image/jpeg" || len(got.Account.Picture) != 4 || len(got.Invitations) != 1 || got.Invitations[0].Note != "test" || len(got.Organizations) != 1 || got.Organizations[0].Role != "owner" {
		t.Fatal("incomplete account export")
	}
	for _, secret := range []string{token, confirmation, session.Value, "example password", "password_hash"} {
		if strings.Contains(download.Body.String(), secret) {
			t.Fatal("export contains credentials")
		}
	}
	other := e.personSession(t, "second@example.org", "Second")
	proof := cookieNamed(registered, "__Host-calbridge_csrf")
	if proof == nil {
		t.Fatal("missing proof")
	}
	for i, want := range []string{"First", "first"} {
		address := []string{"second@example.org", "third@example.org"}[i]
		if i == 1 {
			if _, err := e.owner(t).Exec(t.Context(), "UPDATE accounts_go.account_profiles SET display_name=NULL WHERE account_id=$1", me.Id); err != nil {
				t.Fatal(err)
			}
		}
		r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/shares", strings.NewReader(`{"email":"`+address+`","level":"busy"}`))
		r.Host = apiHost
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", appURL)
		r.Header.Set("X-CSRF-Token", proof.Value)
		r.AddCookie(session)
		r.AddCookie(proof)
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, r)
		if rec.Code != 201 {
			t.Fatal(rec.Code)
		}
		msg := e.mail.Messages()[i]
		if !strings.HasPrefix(msg.Subject, want+" ") {
			t.Fatalf("sender %q", msg.Subject)
		}
		if i == 0 {
			link := linkToken.FindStringSubmatch(msg.Text)[1]
			accepted := e.send("POST", "/v1/shares/accept", `{"token":"`+link+`"}`, other)
			if accepted.Code != 200 || decode[gen.Share](t, accepted).OtherName != "first" {
				t.Fatal("missing organization name")
			}
		}
	}
	if user := decode[account.Export](t, e.req("GET", "/v1/me/export", nil, other)); user.Account.Picture != nil || user.Account.ID == me.Id {
		t.Fatal("profile crossed accounts")
	}
}

func signupBody(token, confirmation string) string {
	return `{"email":"first@example.org","password":"example password","invited_signup":{"token":"` + token + `","confirmation":"` + confirmation + `"}}`
}

func (e *authEnv) checkSignup(t *testing.T, want int) {
	t.Helper()
	var ok bool
	err := e.owner(t).QueryRow(t.Context(), `SELECT
 (SELECT count(*) FROM accounts_go.accounts)=$1 AND
 (SELECT count(*) FROM public.accounts)=$1 AND
 (SELECT count(*) FROM public.organizations)=$1 AND
 (SELECT count(*) FROM public.organization_members)=$1 AND
 (SELECT count(*) FROM public.audit_events WHERE action='identity.added')=$1 AND
 (SELECT count(*) FROM accounts_go.sessions)=$1 AND
 (SELECT count(*) FROM accounts_go.invitation_acceptances)=$1 AND
 (SELECT uses FROM accounts_go.invitations)=$1`, want).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("expected %d complete signups: %v", want, err)
	}
}

func TestRefusedSignup(t *testing.T) {
	for _, tc := range []struct {
		name, sql, code string
		status          int
	}{
		{"expired", `UPDATE accounts_go.invitations SET created_at=now()-interval '2 days',expires_at=now()-interval '1 day',confirmation_hash=NULL,confirmation_expires_at=NULL`, "invitation_expired", 410},
		{"revoked", "", "invitation_revoked", 410},
		{"mismatch", "", "invitation_mismatch", 403},
		{"membership", `ALTER TABLE public.organization_members ADD CONSTRAINT refuse_owner CHECK(role<>'owner')`, "internal", 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, token, confirmation, id := confirmedInvitation(t)
			body := signupBody(token, confirmation)
			switch tc.name {
			case "revoked":
				if err := e.service.Shared.RevokeServerInvitation(t.Context(), uuid.MustParse(id)); err != nil {
					t.Fatal(err)
				}
			case "mismatch":
				body = strings.Replace(body, "first@", "another@", 1)
			default:
				if _, err := e.owner(t).Exec(t.Context(), tc.sql); err != nil {
					t.Fatal(err)
				}
			}
			rec := e.send("POST", "/auth/v1/accounts", body, nil)
			if rec.Code != tc.status || decode[struct{ Code string }](t, rec).Code != tc.code {
				t.Fatalf("%s returned %d", tc.name, rec.Code)
			}
			e.checkSignup(t, 0)
			if tc.name == "membership" {
				if _, err := e.owner(t).Exec(t.Context(), "ALTER TABLE public.organization_members DROP CONSTRAINT refuse_owner"); err != nil {
					t.Fatal(err)
				}
				e.sharedWrite(t, "POST", "accounts", []byte(body), nil, nil, 201)
				e.checkSignup(t, 1)
			}
		})
	}
}

func TestConcurrentSignup(t *testing.T) {
	e, token, confirmation, _ := confirmedInvitation(t)
	body := signupBody(token, confirmation)
	results := make(chan int, 2)
	for range 2 {
		go func() { results <- e.send("POST", "/auth/v1/accounts", body, nil).Code }()
	}
	a, b := <-results, <-results
	if b == 201 {
		a, b = b, a
	}
	if a != 201 || (b != 409 && b != 410) {
		t.Fatalf("signups returned %d and %d", a, b)
	}
	e.checkSignup(t, 1)
}

func TestDeletionConfirmationIsSingleUse(t *testing.T) {
	in := &testInbox{}
	e, token, confirmation, _ := invitationWithInbox(t, in)
	registered := e.sharedWrite(t, "POST", "accounts", []byte(signupBody(token, confirmation)), nil, nil, 201)
	session := cookieNamed(registered, httpserver.SessionCookie)
	csrf := cookieNamed(registered, "__Host-calbridge_csrf")
	if session == nil || csrf == nil {
		t.Fatal("missing session or CSRF cookie")
	}
	other := e.personSession(t, "second@example.org", "Second")
	ctx := t.Context()
	owner := e.owner(t)
	me := decode[gen.Me](t, e.req("GET", "/v1/me", nil, session))
	login := e.sharedWrite(t, "POST", "sessions", []byte(`{"email":"first@example.org","password":"example password"}`), nil, nil, 200)
	second := cookieNamed(login, httpserver.SessionCookie)
	if second == nil || second.Value == session.Value {
		t.Fatal("missing second session")
	}
	keys, err := secretbox.New("a", map[string][]byte{"a": bytes.Repeat([]byte{7}, secretbox.KeySize)})
	if err != nil {
		t.Fatal(err)
	}
	store := &calendar.Store{Pool: e.pool, Keys: keys}
	grant, err := store.CreateGrant(ctx, me.PersonalOrganizationId, me.Id, "microsoft", connector.Account{ID: "first"}, connector.Credential{AccessToken: config.Secret("fixture"), RefreshToken: "fixture", Expiry: time.Now().Add(time.Hour), Scopes: []string{"calendar"}})
	if err != nil {
		t.Fatal(err)
	}
	const path = "accounts/current/deletion"
	request := func() string {
		t.Helper()
		in.deletion = ""
		if w := e.providerPost(path, `{"current_password":"example password"}`, session, csrf); w.Code != 202 || in.deletion == "" {
			t.Fatalf("request: %d", w.Code)
		}
		return `{"token":"` + in.deletion + `"}`
	}
	first := request()
	r := httptest.NewRequestWithContext(t.Context(), "DELETE", "/auth/v1/"+path, nil)
	r.Host = apiHost
	r.Header.Set("Origin", appURL)
	r.Header.Set("X-CSRF-Token", csrf.Value)
	r.AddCookie(session)
	r.AddCookie(csrf)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	if rec.Code != 204 || e.providerPost("account-deletions/preview", first).Code != 400 {
		t.Fatalf("withdrawal: %d", rec.Code)
	}
	expired := request()
	if _, err := owner.Exec(ctx, `UPDATE accounts_go.account_mail_tokens SET created_at=now()-interval '31 minutes',expires_at=now()-interval '1 minute' WHERE account_id=$1 AND purpose='deletion'`, me.Id); err != nil {
		t.Fatal(err)
	}
	if e.providerPost("account-deletions/confirm", expired).Code != 400 {
		t.Fatal("expired link accepted")
	}
	link := request()
	if _, err := owner.Exec(ctx, `UPDATE accounts_go.account_mail_tokens SET created_at=now()-interval '29 minutes',expires_at=now()+interval '1 minute' WHERE account_id=$1 AND purpose='deletion'`, me.Id); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if e.providerPost("account-deletions/preview", link).Code != 200 || e.req("GET", "/v1/me", nil, session).Code != 200 {
			t.Fatal("preview changed account access")
		}
	}
	if err := e.service.Shared.RunPendingDeletions(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Credential(ctx, me.PersonalOrganizationId, grant); err != nil {
		t.Fatal(err)
	}
	var active bool
	if err := owner.QueryRow(ctx, `SELECT state='active' AND deletion_requested_at IS NULL FROM accounts WHERE id=$1`, me.Id).Scan(&active); err != nil || !active {
		t.Fatalf("premature deletion: %v", err)
	}
	before := time.Now().Add(-time.Second)
	for _, want := range []int{202, 400} {
		if got := e.providerPost("account-deletions/confirm", link).Code; got != want {
			t.Fatalf("confirm = %d, want %d", got, want)
		}
	}
	if e.req("GET", "/v1/me", nil, session).Code != 401 || e.req("GET", "/v1/me", nil, second).Code != 401 || e.req("GET", "/v1/me", nil, other).Code != 200 {
		t.Fatal("wrong session after deletion")
	}
	if err := e.service.Shared.RunPendingDeletions(ctx); err != nil {
		t.Fatal(err)
	}
	var started time.Time
	if err := owner.QueryRow(ctx, `SELECT deletion_requested_at FROM accounts WHERE id=$1 AND state='deleting'`, me.Id).Scan(&started); err != nil || started.Before(before) {
		t.Fatalf("wrong cleanup start: %v, %v", started, err)
	}
	cleanup := account.Service{Pool: e.pool, Credentials: store, Connectors: map[string]any{"microsoft": struct{}{}}}
	if err := cleanup.FinishDeletions(ctx); err != nil {
		t.Fatal(err)
	}
	if err := e.service.Shared.RunPendingDeletions(ctx); err != nil {
		t.Fatal(err)
	}
	var erased bool
	if err := owner.QueryRow(ctx, `SELECT NOT EXISTS(SELECT FROM accounts WHERE id=$1) AND NOT EXISTS(SELECT FROM accounts_go.accounts WHERE id=$1) AND NOT EXISTS(SELECT FROM calendar_grants WHERE id=$2)`, me.Id, grant).Scan(&erased); err != nil || !erased {
		t.Fatalf("incomplete cleanup: %v", err)
	}
	if strings.Contains(e.logs.String(), in.deletion) || strings.Contains(e.logs.String(), "first@example.org") {
		t.Error("private data in log")
	}
}

func TestDeletionWithoutMail(t *testing.T) {
	e, token, confirmation, _ := confirmedInvitation(t)
	registered := e.sharedWrite(t, "POST", "accounts", []byte(signupBody(token, confirmation)), nil, nil, 201)
	session := cookieNamed(registered, httpserver.SessionCookie)
	csrf := cookieNamed(registered, "__Host-calbridge_csrf")
	if session == nil || csrf == nil {
		t.Fatal("missing session or CSRF cookie")
	}
	ctx := t.Context()
	me := decode[gen.Me](t, e.req("GET", "/v1/me", nil, session))
	// Keep the verified account and restart the handler without SMTP.
	origins := []string{appURL}
	svc, err := signin.New(ctx, e.pool, nil, config.Config{AppURL: appURL, AllowedOrigins: origins}, httpserver.AccountLimits(100), nil)
	if err != nil {
		t.Fatal(err)
	}
	e.h, err = httpserver.New(httpserver.Options{Database: e.pool, SignIn: svc, AppURL: appURL, AllowedOrigins: origins, AllowedHosts: []string{apiHost}})
	if err != nil {
		t.Fatal(err)
	}
	if w := e.providerPost("accounts/current/deletion", `{"current_password":"example password"}`, session, csrf); w.Code != 202 || e.req("GET", "/v1/me", nil, session).Code != 401 {
		t.Fatalf("expected immediate acceptance, got %d", w.Code)
	}
	if err := svc.Shared.RunPendingDeletions(ctx); err != nil {
		t.Fatal(err)
	}
	var erased bool
	if err := e.owner(t).QueryRow(ctx, `SELECT NOT EXISTS(SELECT FROM accounts WHERE id=$1) AND NOT EXISTS(SELECT FROM accounts_go.accounts WHERE id=$1)`, me.Id).Scan(&erased); err != nil || !erased {
		t.Fatalf("incomplete cleanup: %v", err)
	}
}

func TestSessionUpgrade(t *testing.T) {
	e, token, confirmation, _ := confirmedInvitation(t)
	ctx := t.Context()
	owner := e.owner(t)
	// Return to the last accounts-go 0.7.0 migration before creating the account.
	for range 4 {
		if err := (accounts.PostgresConfig{}).Rollback(ctx, owner); err != nil {
			t.Fatal(err)
		}
	}
	registered := e.sharedWrite(t, "POST", "accounts", []byte(signupBody(token, confirmation)), nil, nil, 201)
	old := cookieNamed(registered, httpserver.SessionCookie)
	if old == nil {
		t.Fatal("missing original session")
	}
	if err := db.Migrate(ctx, e.url, slog.Default()); err != nil {
		t.Fatal(err)
	}
	login := e.sharedWrite(t, "POST", "sessions", []byte(`{"email":"first@example.org","password":"example password"}`), nil, nil, 200)
	current := cookieNamed(login, httpserver.SessionCookie)
	csrf := cookieNamed(login, "__Host-calbridge_csrf")
	if current == nil || csrf == nil {
		t.Fatal("missing login cookies")
	}
	sessions := func() []accounts.SessionInfo {
		return decode[accounts.SessionPage](t, e.req("GET", "/auth/v1/sessions", nil, current)).Items
	}
	if items := sessions(); len(items) != 2 || items[0].Current == items[1].Current {
		t.Fatal("expected original and current sessions")
	}
	headers := http.Header{"Origin": {appURL}, "X-Csrf-Token": {csrf.Value}}
	if got := e.req("POST", "/auth/v1/sessions/logout-others", headers, current, csrf); got.Code != 204 {
		t.Fatal(got.Code)
	}
	if items := sessions(); len(items) != 1 || !items[0].Current {
		t.Fatal("expected only the current session")
	}
	if got := e.req("GET", "/v1/me", nil, old); got.Code != 401 {
		t.Fatal(got.Code)
	}
}

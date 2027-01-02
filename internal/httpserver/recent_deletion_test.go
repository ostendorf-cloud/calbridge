// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	accounts "github.com/ostendorf-cloud/accounts-go"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/httpserver"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
)

const deletionPath = "accounts/current/deletion"

// newMailEnv delivers account mail to the inbox and offers the sign-in by email link.
func newMailEnv(t *testing.T, in *testInbox) *authEnv {
	t.Helper()
	return newAuthEnv(t, func(o *httpserver.Options) {
		svc, err := o.SignIn.Shared.WithMail(accounts.MailConfig{Mail: in, Submit: func(work func(context.Context)) bool { work(t.Context()); return true }})
		if err != nil {
			t.Fatal(err)
		}
		if svc, err = svc.WithEmailSignIn(); err != nil {
			t.Fatal(err)
		}
		o.SignIn.Shared = svc
	})
}

// browser is one signed-in person.
type browser struct {
	id            uuid.UUID
	session, csrf *http.Cookie
}

// emailSignIn signs in through an emailed link. An invitation token creates the account.
func (e *authEnv) emailSignIn(t *testing.T, in *testInbox, email, invitation string) browser {
	t.Helper()
	in.signIn = ""
	body := `{"email":"` + email + `"}`
	if invitation != "" {
		body = `{"email":"` + email + `","invited_signup":{"token":"` + invitation + `"}}`
	}
	e.sharedWrite(t, "POST", "email-sign-ins", []byte(body), nil, nil, 202)
	if in.signIn == "" {
		t.Fatal("missing sign-in link")
	}
	w := e.sharedWrite(t, "POST", "email-sign-ins/confirm", []byte(`{"token":"`+in.signIn+`"}`), nil, nil, 200)
	b := browser{session: cookieNamed(w, httpserver.SessionCookie), csrf: cookieNamed(w, "__Host-calbridge_csrf")}
	if b.session == nil || b.csrf == nil {
		t.Fatal("missing session or CSRF cookie")
	}
	b.id = decode[gen.Me](t, e.req("GET", "/v1/me", nil, b.session)).Id
	return b
}

func (e *authEnv) invite(t *testing.T, email string) string {
	t.Helper()
	result, err := e.service.Shared.CreateServerInvitation(t.Context(), accounts.InvitationInput{Delivery: "link", Email: &email, ExpiresAt: time.Now().UTC().Add(time.Hour), Inviter: "calbridge", Purpose: "calbridge", Payload: []byte("{}")})
	if err != nil {
		t.Fatal(err)
	}
	_, token, _ := strings.Cut(*result.Link, "#")
	return token
}

// ageSignIn moves the full sign-in of a session into the past. The session stays valid.
func (e *authEnv) ageSignIn(t *testing.T, id uuid.UUID, age time.Duration) {
	t.Helper()
	tag, err := e.owner(t).Exec(t.Context(), `UPDATE accounts_go.credential_authorizations
 SET created_at=now()-make_interval(secs => $2::double precision) WHERE account_id=$1 AND stage='session'`, id, age.Seconds())
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("aged %d sign-ins: %v", tag.RowsAffected(), err)
	}
}

// refuseEmptyProof checks the reason of a refusal and that it leaves no request and no mail.
func (e *authEnv) refuseEmptyProof(t *testing.T, in *testInbox, b browser, status int, code string) {
	t.Helper()
	in.deletion = ""
	w := e.providerPost(deletionPath, `{}`, b.session, b.csrf)
	if got := decode[struct{ Code string }](t, w).Code; w.Code != status || got != code {
		t.Fatalf("empty proof = %d %q, want %d %q", w.Code, got, status, code)
	}
	var requested bool
	if err := e.owner(t).QueryRow(t.Context(), `SELECT EXISTS(SELECT FROM accounts_go.account_mail_tokens WHERE account_id=$1 AND purpose='deletion')
 OR EXISTS(SELECT FROM accounts_go.account_deletions WHERE account_id=$1)`, b.id).Scan(&requested); err != nil || requested || in.deletion != "" {
		t.Fatalf("request after a refusal = %v, mail %v, error %v", requested, in.deletion != "", err)
	}
	if got := e.req("GET", "/v1/me", nil, b.session).Code; got != 200 {
		t.Fatalf("access after a refusal = %d", got)
	}
}

func (e *authEnv) deletionPending(t *testing.T, b browser) bool {
	t.Helper()
	w := e.req("GET", "/auth/v1/"+deletionPath, nil, b.session)
	if w.Code != 200 {
		t.Fatalf("deletion state = %d", w.Code)
	}
	return decode[accounts.DeletionStatus](t, w).Pending
}

func TestDeletionAfterARecentSignIn(t *testing.T) {
	in := &testInbox{}
	e := newMailEnv(t, in)
	ctx := t.Context()
	owner := e.owner(t)
	const email = "first@example.org"
	person := e.emailSignIn(t, in, email, e.invite(t, email))
	request := func() string {
		t.Helper()
		in.deletion = ""
		w := e.providerPost(deletionPath, `{}`, person.session, person.csrf)
		if w.Code != 202 || decode[struct{ Status string }](t, w).Status != "confirmation_pending" || in.deletion == "" {
			t.Fatalf("request = %d, mail %v", w.Code, in.deletion != "")
		}
		if !e.deletionPending(t, person) || e.req("GET", "/v1/me", nil, person.session).Code != 200 {
			t.Fatal("the request did not wait for the link")
		}
		return `{"token":"` + in.deletion + `"}`
	}

	e.ageSignIn(t, person.id, 10*time.Minute+5*time.Second)
	e.refuseEmptyProof(t, in, person, 403, "fresh_authentication_required")

	// The real clock runs on, so stay a little under the limit.
	e.ageSignIn(t, person.id, 9*time.Minute+30*time.Second)
	withdrawn := request()
	headers := http.Header{"Origin": {appURL}, "X-Csrf-Token": {person.csrf.Value}}
	if got := e.req("DELETE", "/auth/v1/"+deletionPath, headers, person.session, person.csrf).Code; got != 204 || e.deletionPending(t, person) {
		t.Fatalf("withdrawal = %d", got)
	}
	if got := e.providerPost("account-deletions/confirm", withdrawn).Code; got != 400 {
		t.Fatalf("withdrawn link = %d", got)
	}

	if _, err := owner.Exec(ctx, "UPDATE accounts_go.accounts SET email_verified_at=NULL WHERE id=$1", person.id); err != nil {
		t.Fatal(err)
	}
	e.refuseEmptyProof(t, in, person, 400, "invalid")
	if _, err := owner.Exec(ctx, "UPDATE accounts_go.accounts SET email_verified_at=now() WHERE id=$1", person.id); err != nil {
		t.Fatal(err)
	}

	withMail := e.h
	origins := []string{appURL}
	silent, err := signin.New(ctx, e.pool, nil, config.Config{AppURL: appURL, AllowedOrigins: origins}, httpserver.AccountLimits(100), nil)
	if err != nil {
		t.Fatal(err)
	}
	if e.h, err = httpserver.New(httpserver.Options{Database: e.pool, SignIn: silent, AppURL: appURL, AllowedOrigins: origins, AllowedHosts: []string{apiHost}}); err != nil {
		t.Fatal(err)
	}
	e.refuseEmptyProof(t, in, person, 400, "invalid")
	e.h = withMail

	link := request()
	// The feature is off, but accounts-go clears its challenges whenever an account ends.
	if _, err := owner.Exec(ctx, `INSERT INTO accounts_go.email_passkey_challenges(id,account_id,created_at,updated_at,expires_at,challenge_hash,stage,email_binding)
 VALUES(uuidv7(),$1,now(),now(),now()+interval '5 minutes',sha256('challenge'),'login',sha256('binding'))`, person.id); err != nil {
		t.Fatal(err)
	}
	if got := e.providerPost("account-deletions/confirm", link).Code; got != 202 {
		t.Fatalf("confirm = %d", got)
	}
	if got := e.req("GET", "/v1/me", nil, person.session).Code; got != 401 {
		t.Fatalf("access after the confirmation = %d", got)
	}
	var challenges int
	if err := owner.QueryRow(ctx, "SELECT count(*) FROM accounts_go.email_passkey_challenges WHERE account_id=$1", person.id).Scan(&challenges); err != nil || challenges != 0 {
		t.Fatalf("%d challenges remain, error %v", challenges, err)
	}
	if err := e.service.Shared.RunPendingDeletions(ctx); err != nil {
		t.Fatal(err)
	}
	var erased bool
	if err := owner.QueryRow(ctx, `SELECT NOT EXISTS(SELECT FROM public.accounts WHERE id=$1) AND NOT EXISTS(SELECT FROM accounts_go.accounts WHERE id=$1)`, person.id).Scan(&erased); err != nil || !erased {
		t.Fatalf("erased = %v, error %v", erased, err)
	}
}

// A recent sign-in never replaces a password the account has.
func TestEmptyDeletionProofWithAPassword(t *testing.T) {
	in := &testInbox{}
	e, token, confirmation, _ := invitationWithInbox(t, in)
	w := e.sharedWrite(t, "POST", "accounts", []byte(signupBody(token, confirmation)), nil, nil, 201)
	person := browser{session: cookieNamed(w, httpserver.SessionCookie), csrf: cookieNamed(w, "__Host-calbridge_csrf")}
	if person.session == nil || person.csrf == nil {
		t.Fatal("missing session or CSRF cookie")
	}
	person.id = decode[gen.Me](t, e.req("GET", "/v1/me", nil, person.session)).Id
	e.refuseEmptyProof(t, in, person, 400, "invalid")
	e.ageSignIn(t, person.id, 11*time.Minute)
	e.refuseEmptyProof(t, in, person, 400, "invalid")
}

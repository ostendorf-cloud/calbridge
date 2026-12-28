// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/httpserver"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
	"github.com/ostendorf-cloud/calbridge/internal/signin/apple"
	"github.com/ostendorf-cloud/calbridge/internal/signin/google"
	"github.com/ostendorf-cloud/calbridge/internal/signin/microsoft"
)

// fakeMicrosoft stands in for the Microsoft client, like fakeGoogle.
type fakeMicrosoft struct {
	mu       sync.Mutex
	claims   microsoft.Claims
	verifier string
	nonce    string
}

func (f *fakeMicrosoft) AuthCodeURL(state, nonce, verifier string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nonce, f.verifier = nonce, verifier
	return "https://login.example.net/auth?" + url.Values{"state": {state}, "nonce": {nonce}}.Encode()
}

func (f *fakeMicrosoft) Exchange(_ context.Context, code, verifier, nonce string) (microsoft.Claims, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if code != goodCode || verifier != f.verifier || nonce != f.nonce {
		return microsoft.Claims{}, errors.New("fake: exchange refused")
	}
	return f.claims, nil
}

// startAt opens a start or link route and returns the cookie of the browser and the state.
func (e *authEnv) startAt(t *testing.T, target string, cookies ...*http.Cookie) (*http.Cookie, string) {
	t.Helper()
	rec := e.req(http.MethodGet, target, nil, cookies...)
	if rec.Code != http.StatusFound {
		t.Fatalf("%s: status = %d: %s", target, rec.Code, rec.Body)
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return cookieNamed(rec, httpserver.AttemptCookie), loc.Query().Get("state")
}

func (e *authEnv) microsoftCallback(state string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	return e.req(http.MethodGet, "/v1/auth/microsoft/callback?code="+goodCode+"&state="+state, nil, cookies...)
}

// signInMicrosoft registers or signs in with the identity of fakeMicrosoft.
func (e *authEnv) signInMicrosoft(t *testing.T, invitationToken string) *http.Cookie {
	t.Helper()
	target := "/v1/auth/microsoft/start"
	if invitationToken != "" {
		target += "?invitation=" + invitationToken
	}
	browser, state := e.startAt(t, target)
	rec := e.microsoftCallback(state, browser)
	if got := rec.Header().Get("Location"); got != appURL+"/" {
		t.Fatalf("microsoft callback: Location = %q", got)
	}
	return cookieNamed(rec, httpserver.SessionCookie)
}

var originHeader = http.Header{"Origin": {appURL}}

func (e *authEnv) identities(t *testing.T, query string, session *http.Cookie) gen.IdentityList {
	t.Helper()
	rec := e.req(http.MethodGet, "/v1/me/identities"+query, nil, session)
	if rec.Code != http.StatusOK {
		t.Fatalf("list identities: status = %d: %s", rec.Code, rec.Body)
	}
	var out gen.IdentityList
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func wantLinkRedirect(t *testing.T, rec *httptest.ResponseRecorder, query string) {
	t.Helper()
	want := appURL + "/settings/identities?" + query
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != want {
		t.Errorf("answer = %d %q, want 302 %q", rec.Code, rec.Header().Get("Location"), want)
	}
}

func TestSignInWithMicrosoft(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t)
	session := e.signInMicrosoft(t, e.invite(t, "anna@work.example"))
	if got := e.req(http.MethodGet, "/v1/me", nil, session).Code; got != http.StatusOK {
		t.Errorf("/v1/me = %d", got)
	}
	// Anna's address is known: a Google identity with it is not merged.
	e.google.claims.Email = "anna@work.example"
	e.google.claims.Subject = "g-other"
	browser, state := e.start(t, "")
	wantError(t, e.callback(goodCode, state, browser), gen.SigninErrorEmailInUse)
}

func TestMicrosoftOff(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t, func(o *httpserver.Options) { o.Microsoft = nil })
	session := e.signIn(t, e.invite(t, "anna@example.org"))
	for _, target := range []string{
		"/v1/auth/microsoft/start", "/v1/auth/microsoft/callback?code=x&state=y", "/v1/auth/microsoft/link",
	} {
		rec := e.req(http.MethodGet, target, nil, session)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404", target, rec.Code)
			continue
		}
		if p := readProblem(t, rec); p.Code != gen.ErrorCodeNotFound {
			t.Errorf("%s: code = %q", target, p.Code)
		}
	}
}

func TestLinkStartNeedsASession(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t)
	for _, provider := range []string{"oidc", "google", "microsoft", "apple"} {
		if got := e.req(http.MethodGet, "/v1/auth/"+provider+"/link", nil).Code; got != http.StatusUnauthorized {
			t.Errorf("%s link without a session: status = %d, want 401", provider, got)
		}
	}
	session := e.signIn(t, e.invite(t, "anna@example.org"))
	if got := e.req(http.MethodGet, "/v1/auth/github/link", nil, session).Code; got != http.StatusBadRequest {
		t.Errorf("an unknown provider: status = %d, want 400", got)
	}
}

func TestLinkFlow(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t)
	session := e.signIn(t, e.invite(t, "anna@example.org"))

	rec := e.req(http.MethodGet, "/v1/auth/microsoft/link", nil, session)
	if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "https://login.example.net/auth") {
		t.Fatalf("link start = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	browser := cookieNamed(rec, httpserver.AttemptCookie)
	wantFlags(t, browser, 600)
	loc, _ := url.Parse(rec.Header().Get("Location"))

	done := e.microsoftCallback(loc.Query().Get("state"), browser, session)
	wantLinkRedirect(t, done, "linked=microsoft")
	if c := cookieNamed(done, httpserver.SessionCookie); c != nil {
		t.Errorf("a link rotated the session: %+v", c)
	}
	if got := e.req(http.MethodGet, "/v1/me", nil, session).Code; got != http.StatusOK {
		t.Errorf("the session after the link answers %d, want 200", got)
	}

	list := e.identities(t, "", session)
	if len(list.Items) != 2 || list.NextCursor != nil {
		t.Fatalf("identities = %+v", list)
	}
	if list.Items[0].Provider != "google" || list.Items[1].Provider != "microsoft" || list.Items[1].Email != "anna@work.example" {
		t.Errorf("items = %+v", list.Items)
	}
	body := e.req(http.MethodGet, "/v1/me/identities", nil, session).Body.String()
	for _, secret := range []string{"sub-1", "m-1", "subject"} {
		if strings.Contains(body, secret) {
			t.Errorf("the list shows %q: %s", secret, body)
		}
	}

	// The identity signs in to the same account, and the same one can be linked again.
	e.signInMicrosoft(t, "")
	browser, state := e.startAt(t, "/v1/auth/microsoft/link", session)
	wantLinkRedirect(t, e.microsoftCallback(state, browser, session), "linked=microsoft")
	if got := e.identities(t, "", session); len(got.Items) != 2 {
		t.Errorf("identities after a second link = %d, want 2", len(got.Items))
	}
}

func TestLinkCallbackNeedsTheSameSession(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t)
	anna := e.signIn(t, e.invite(t, "anna@example.org"))
	e.google.claims = google2("g-2", "bob@example.org")
	bob := e.signIn(t, e.invite(t, "bob@example.org"))

	tests := []struct {
		name    string
		cookies func(browser *http.Cookie) []*http.Cookie
	}{
		{"no session", func(b *http.Cookie) []*http.Cookie { return []*http.Cookie{b} }},
		{"garbage session", func(b *http.Cookie) []*http.Cookie {
			return []*http.Cookie{b, {Name: httpserver.SessionCookie, Value: "garbage"}} //nolint:gosec // A request cookie of a test.
		}},
		{"session of another account", func(b *http.Cookie) []*http.Cookie { return []*http.Cookie{b, bob} }},
	}
	for _, tt := range tests {
		browser, state := e.startAt(t, "/v1/auth/microsoft/link", anna)
		rec := e.microsoftCallback(state, tt.cookies(browser)...)
		wantLinkRedirect(t, rec, "error=signin_failed")
		if c := cookieNamed(rec, httpserver.SessionCookie); c != nil {
			t.Errorf("%s: a session cookie was set", tt.name)
		}
	}
	if got := e.identities(t, "", anna); len(got.Items) != 1 {
		t.Errorf("anna has %d identities, want 1", len(got.Items))
	}
	if got := e.identities(t, "", bob); len(got.Items) != 1 {
		t.Errorf("bob has %d identities, want 1", len(got.Items))
	}

	// A provider that refuses ends in the settings too.
	browser, state := e.startAt(t, "/v1/auth/microsoft/link", anna)
	rec := e.req(http.MethodGet, "/v1/auth/microsoft/callback?error=access_denied&state="+state, nil, browser, anna)
	wantLinkRedirect(t, rec, "error=signin_failed")
}

func TestLinkOfAnIdentityOfAnotherAccountRedirects(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t)
	e.signInMicrosoft(t, e.invite(t, "anna@work.example")) // anna owns microsoft m-1
	e.google.claims = google2("g-2", "bob@example.org")
	bob := e.signIn(t, e.invite(t, "bob@example.org"))

	browser, state := e.startAt(t, "/v1/auth/microsoft/link", bob)
	rec := e.microsoftCallback(state, browser, bob)
	wantLinkRedirect(t, rec, "error=identity_in_use")
	if strings.Contains(rec.Header().Get("Location"), "anna") {
		t.Error("the answer names the owner")
	}
	if got := e.identities(t, "", bob); len(got.Items) != 1 {
		t.Errorf("bob has %d identities, want 1", len(got.Items))
	}
}

func TestListIdentitiesNeedsASessionAndPages(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t)
	if got := e.req(http.MethodGet, "/v1/me/identities", nil).Code; got != http.StatusUnauthorized {
		t.Errorf("without a session: status = %d, want 401", got)
	}
	session := e.signIn(t, e.invite(t, "anna@example.org"))
	browser, state := e.startAt(t, "/v1/auth/microsoft/link", session)
	wantLinkRedirect(t, e.microsoftCallback(state, browser, session), "linked=microsoft")

	first := e.identities(t, "?limit=1", session)
	if len(first.Items) != 1 || first.NextCursor == nil {
		t.Fatalf("first page = %+v", first)
	}
	second := e.identities(t, "?limit=1&cursor="+url.QueryEscape(*first.NextCursor), session)
	if len(second.Items) != 1 || second.NextCursor != nil || second.Items[0].Id == first.Items[0].Id {
		t.Errorf("second page = %+v", second)
	}
	for _, q := range []string{"?cursor=nope", "?limit=0", "?limit=101"} {
		if got := e.req(http.MethodGet, "/v1/me/identities"+q, nil, session).Code; got != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", q, got)
		}
	}
}

func TestDeleteIdentity(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t)
	session := e.signIn(t, e.invite(t, "anna@example.org"))
	browser, state := e.startAt(t, "/v1/auth/microsoft/link", session)
	wantLinkRedirect(t, e.microsoftCallback(state, browser, session), "linked=microsoft")
	items := e.identities(t, "", session).Items
	target := func(id uuid.UUID) string { return "/v1/me/identities/" + id.String() }

	if got := e.req(http.MethodDelete, target(items[1].Id), nil, session).Code; got != http.StatusForbidden {
		t.Errorf("without an Origin: status = %d, want 403", got)
	}
	if got := e.req(http.MethodDelete, target(items[1].Id), http.Header{"Origin": {"https://evil.example.net"}}, session).Code; got != http.StatusForbidden {
		t.Errorf("foreign Origin: status = %d, want 403", got)
	}
	if got := len(e.identities(t, "", session).Items); got != 2 {
		t.Fatalf("a refused delete removed an identity: %d left", got)
	}
	if got := e.req(http.MethodDelete, target(uuid.New()), originHeader, session).Code; got != http.StatusNotFound {
		t.Errorf("unknown identity: status = %d, want 404", got)
	}
	if got := e.req(http.MethodDelete, target(items[1].Id), originHeader).Code; got != http.StatusUnauthorized {
		t.Errorf("without a session: status = %d, want 401", got)
	}

	if got := e.req(http.MethodDelete, target(items[1].Id), originHeader, session).Code; got != http.StatusNoContent {
		t.Fatalf("delete: status = %d, want 204", got)
	}
	rec := e.req(http.MethodDelete, target(items[0].Id), originHeader, session)
	if rec.Code != http.StatusConflict {
		t.Fatalf("the last identity: status = %d, want 409", rec.Code)
	}
	if p := readProblem(t, rec); p.Code != gen.ErrorCodeLastIdentity {
		t.Errorf("code = %q, want last_identity", p.Code)
	}

	// An identity of another account is not found.
	e.google.claims = google2("g-2", "bob@example.org")
	bob := e.signIn(t, e.invite(t, "bob@example.org"))
	if got := e.req(http.MethodDelete, target(items[0].Id), originHeader, bob).Code; got != http.StatusNotFound {
		t.Errorf("foreign identity: status = %d, want 404", got)
	}
}

func google2(subject, email string) google.Claims {
	return google.Claims{Subject: subject, Email: email, Name: "Bob", Locale: "en"}
}

// linkApple starts a link of an Apple identity as the account of the session.
func (e *authEnv) linkApple(t *testing.T, session *http.Cookie) (*http.Cookie, string) {
	t.Helper()
	return e.startAt(t, "/v1/auth/apple/link", session)
}

// TestLinkAppleWithARelayAddress: Apple returns with a cross-site POST, the GET it is sent to
// links the identity, and the identity then signs in to the same account. The relay address is
// kept as it comes.
func TestLinkAppleWithARelayAddress(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t)
	session := e.signIn(t, e.invite(t, "anna@example.org"))
	e.apple.claims = apple.Claims{Subject: "apple-9", Email: "abc@privaterelay.appleid.com", Relay: true}

	browser, state := e.linkApple(t, session)
	done := e.returnFromApple(t, url.Values{"code": {goodCode}, "state": {state}}, browser, session)
	wantLinkRedirect(t, done, "linked=apple")
	if c := cookieNamed(done, httpserver.SessionCookie); c != nil {
		t.Errorf("a link rotated the session: %+v", c)
	}
	list := e.req(http.MethodGet, "/v1/me/identities", nil, session)
	var got gen.IdentityList
	if err := json.Unmarshal(list.Body.Bytes(), &got); err != nil || len(got.Items) != 2 {
		t.Fatalf("identities = %s, %v", list.Body, err)
	}
	if last := got.Items[1]; string(last.Provider) != "apple" || last.Email != "abc@privaterelay.appleid.com" {
		t.Errorf("identity = %+v", last)
	}

	browser, state = e.startApple(t, "")
	rec := e.returnFromApple(t, url.Values{"code": {goodCode}, "state": {state}}, browser)
	if rec.Header().Get("Location") != appURL+"/" {
		t.Errorf("sign-in with the linked identity: Location = %q", rec.Header().Get("Location"))
	}
}

func TestLinkAppleFailures(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t)
	session := e.signIn(t, e.invite(t, "anna@example.org"))

	browser, state := e.linkApple(t, session)
	rec := e.returnFromApple(t, url.Values{"error": {appleCancel}, "state": {state}}, browser, session)
	wantLinkRedirect(t, rec, "error=signin_failed")

	// Without the session that started the link nothing is added.
	browser, state = e.linkApple(t, session)
	rec = e.returnFromApple(t, url.Values{"code": {goodCode}, "state": {state}}, browser)
	wantLinkRedirect(t, rec, "error=signin_failed")

	if rec := e.req(http.MethodGet, "/v1/auth/apple/link", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("link without a session: status = %d, want 401", rec.Code)
	}
	off := newAuthEnv(t, func(o *httpserver.Options) { o.Apple = nil })
	other := off.signIn(t, off.invite(t, "anna@example.org"))
	if rec := off.req(http.MethodGet, "/v1/auth/apple/link", nil, other); rec.Code != http.StatusNotFound {
		t.Errorf("link with Apple off: status = %d, want 404", rec.Code)
	}
}

type fakeOIDC struct {
	fakeMicrosoft
	identity signin.Claims
}

func (f *fakeOIDC) Exchange(_ context.Context, code, verifier, nonce string) (signin.Claims, error) {
	if code != goodCode || nonce != f.nonce || verifier != f.verifier {
		return signin.Claims{}, errors.New("invalid attempt")
	}
	return f.identity, nil
}

func TestOIDCRegistration(t *testing.T) {
	t.Parallel()
	f := &fakeOIDC{identity: signin.Claims{Issuer: "https://login.example.org", Subject: "one", Email: "a@example.org"}}
	e := newAuthEnv(t, func(o *httpserver.Options) {
		o.Google = nil
		o.Microsoft = nil
		o.Apple = nil
		o.OIDC = f
		o.OIDCButtonName = "Example"
	})
	rec := e.req(http.MethodGet, "/v1/auth/providers", nil)
	if strings.TrimSpace(rec.Body.String()) != `{"items":["oidc"],"oidc_button_name":"Example"}` {
		t.Fatal(rec.Body)
	}
	const start = "/v1/auth/oidc/start"
	const callback = "/v1/auth/oidc/callback?code=" + goodCode + "&state="
	finish := func(target string) *httptest.ResponseRecorder {
		b, s := e.startAt(t, target)
		return e.req(http.MethodGet, callback+s, nil, b)
	}
	wantError(t, finish(start), gen.SigninErrorNotRegistered)
	wantError(t, finish(start+"?invitation="+e.invite(t, "b@example.org")), gen.SigninErrorInvitationEmailMismatch)
	target := start + "?invitation=" + e.invite(t, f.identity.Email)
	b, s := e.startAt(t, target)
	wantError(t, e.req(http.MethodGet, callback+s, nil), gen.SigninErrorSigninFailed)
	wantError(t, e.req(http.MethodGet, callback+s+"x", nil, b), gen.SigninErrorSigninFailed)
	b, s = e.startAt(t, target)
	f.nonce = "wrong"
	wantError(t, e.req(http.MethodGet, callback+s, nil, b), gen.SigninErrorSigninFailed)
	b, s = e.startAt(t, target)
	session := cookieNamed(e.req(http.MethodGet, callback+s, nil, b), httpserver.SessionCookie)
	if session == nil {
		t.Fatal("registration failed")
	}
	wantError(t, e.req(http.MethodGet, callback+s, nil, b), gen.SigninErrorSigninFailed)
	first := e.identities(t, "", session).Items[0]
	again := cookieNamed(finish(start), httpserver.SessionCookie)
	if again == nil || e.identities(t, "", again).Items[0].Id != first.Id {
		t.Fatal("returning identity changed")
	}
	f.identity.Issuer = "https://other.example.org"
	wantError(t, finish(start), gen.SigninErrorEmailInUse)
	f.identity.Email = "other@example.org"
	wantError(t, finish(start), gen.SigninErrorNotRegistered)
}

func TestOIDCLink(t *testing.T) {
	t.Parallel()
	f := &fakeOIDC{identity: signin.Claims{Issuer: "https://login.example.org", Subject: "one", Email: "work@example.org"}}
	e := newAuthEnv(t, func(o *httpserver.Options) { o.OIDC = f })
	a := e.signIn(t, e.invite(t, "anna@example.org"))
	b := e.signInMicrosoft(t, e.invite(t, "anna@work.example"))
	link := func(session *http.Cookie, returned ...*http.Cookie) *httptest.ResponseRecorder {
		browser, state := e.startAt(t, "/v1/auth/oidc/link", session)
		return e.req(http.MethodGet, "/v1/auth/oidc/callback?code="+goodCode+"&state="+state, nil, append(returned, browser)...)
	}
	wantLinkRedirect(t, link(a), "error=signin_failed")
	wantLinkRedirect(t, link(a, b), "error=signin_failed")
	rec := link(a, a)
	wantLinkRedirect(t, rec, "linked=oidc")
	if cookieNamed(rec, httpserver.SessionCookie) != nil || len(e.identities(t, "", a).Items) != 2 {
		t.Fatal("session or identity list changed unexpectedly")
	}
	wantLinkRedirect(t, link(b, b), "error=identity_in_use")
}

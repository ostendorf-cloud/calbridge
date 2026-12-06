// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package httpapi_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/google/uuid"
	"github.com/ostendorf-cloud/govue/oidc"

	"github.com/ostendorf-cloud/calbridge/internal/auth"
	"github.com/ostendorf-cloud/calbridge/internal/httpapi"
	"github.com/ostendorf-cloud/calbridge/internal/storage"
	"github.com/ostendorf-cloud/calbridge/internal/storage/storagetest"
)

// These tests cover calbridge's side of govue's account page: the mount,
// the session and CSRF in front of it, the hash slot around the unlink
// and the dispatch of the one callback route. govue's pagetest suite
// joins them once govue#393 lands.

// accountInfo is the part of GET /api/v1/account/info these tests read.
type accountInfo struct {
	Login       string `json:"login"`
	HasPassword bool   `json:"has_password"`
	OIDC        struct {
		Enabled   bool `json:"enabled"`
		Linked    bool `json:"linked"`
		Unlink    bool `json:"unlink"`
		Providers []struct {
			Name string `json:"name"`
		} `json:"providers"`
		Identities []struct {
			ID       string `json:"id"`
			Provider string `json:"provider"`
		} `json:"identities"`
	} `json:"oidc"`
}

// accountFlow is a handler with google configured against a fake issuer
// that can finish a login, and a browser signed in to the local account
// seedAccount creates.
type accountFlow struct {
	store    *storagetest.Store
	client   *http.Client
	baseURL  string
	issuer   string
	setToken func(string)
	me       meResponse
}

func newAccountFlow(t *testing.T) *accountFlow {
	t.Helper()

	issuer, setToken := completeIssuer(t)

	providers, err := auth.NewProviders([]oidc.ProviderConfig{{
		Name: string(storage.IdentityProviderGoogle),
		Config: oidc.Config{
			Issuer:       issuer,
			ClientID:     "a-client-id",
			ClientSecret: "a-client-secret",
			RedirectURL:  "https://calbridge.example.com" + oidc.CallbackPath("google"),
		},
	}})
	if err != nil {
		t.Fatalf("auth.NewProviders() error = %v", err)
	}

	deps := testDeps(t)
	deps.AllowPlainHTTP = true
	deps.AuthProviders = providers
	store := testStore(t, deps)
	login := seedAccount(t, store)

	client, baseURL := testClient(t, build(t, deps))
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	if resp := do(t, client, http.MethodPost, baseURL+"/api/v1/auth/login", login, ""); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("login status = %d, want %d", resp.StatusCode, http.StatusNoContent)
	}

	var me meResponse
	if err := json.NewDecoder(do(t, client, http.MethodGet, baseURL+"/api/v1/me", "", "").Body).Decode(&me); err != nil {
		t.Fatalf("decode /api/v1/me body: %v", err)
	}

	return &accountFlow{store: store, client: client, baseURL: baseURL, issuer: issuer, setToken: setToken, me: me}
}

// startLink starts a link at google and returns the provider address.
func (f *accountFlow) startLink(t *testing.T) *url.URL {
	t.Helper()

	resp := do(t, f.client, http.MethodPost, f.baseURL+"/api/v1/account/oidc/link", `{"provider":"google"}`, f.me.CSRFToken)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("link start status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var body struct {
		Redirect string `json:"redirect"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode the link start body: %v", err)
	}

	target, err := url.Parse(body.Redirect)
	if err != nil {
		t.Fatalf("parse the link redirect: %v", err)
	}

	return target
}

// startSignIn starts a provider sign-in at google and returns the
// provider address.
func (f *accountFlow) startSignIn(t *testing.T) *url.URL {
	t.Helper()

	resp := do(t, f.client, http.MethodGet, f.baseURL+httpapi.ProviderLoginPath("google"), "", "")
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("sign-in start status = %d, want %d", resp.StatusCode, http.StatusSeeOther)
	}

	target, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatalf("parse the sign-in redirect: %v", err)
	}

	return target
}

// finish lets the fake issuer vouch for subject and follows the
// provider's redirect back to the one callback route.
func (f *accountFlow) finish(t *testing.T, target *url.URL, subject, email string) *http.Response {
	t.Helper()

	f.setToken(signIDToken(t, f.issuer, "a-client-id", subject, email, target.Query().Get("nonce")))

	callback := oidc.CallbackPath("google") + "?" +
		url.Values{"state": {target.Query().Get("state")}, "code": {"an-authorization-code"}}.Encode()

	return do(t, f.client, http.MethodGet, f.baseURL+callback, "", "")
}

func (f *accountFlow) info(t *testing.T) accountInfo {
	t.Helper()

	resp := do(t, f.client, http.MethodGet, f.baseURL+"/api/v1/account/info", "", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("info status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var info accountInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		t.Fatalf("decode the info body: %v", err)
	}

	return info
}

func (f *accountFlow) unlink(t *testing.T, id, password string) *http.Response {
	t.Helper()

	body := fmt.Sprintf(`{"id":%q,"current_password":%q}`, id, password)

	return do(t, f.client, http.MethodPost, f.baseURL+"/api/v1/account/oidc/unlink", body, f.me.CSRFToken)
}

// TestTheAccountRoutesNeedASessionAndACSRFToken: the page sits behind
// the session and the protector like every other account route.
func TestTheAccountRoutesNeedASessionAndACSRFToken(t *testing.T) {
	t.Parallel()

	deps := testDeps(t)
	deps.AuthProviders = testProviders(t, storage.IdentityProviderGoogle)

	client, baseURL := testClient(t, build(t, deps))

	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/account/info"},
		{http.MethodPost, "/api/v1/account/oidc/link"},
		{http.MethodPost, "/api/v1/account/oidc/unlink"},
	} {
		resp := do(t, client, route.method, baseURL+route.path, "{}", "")
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s without a session = %d, want %d", route.method, route.path, resp.StatusCode, http.StatusUnauthorized)
		}
	}

	f := newAccountFlow(t)

	for _, path := range []string{"/api/v1/account/oidc/link", "/api/v1/account/oidc/unlink"} {
		resp := do(t, f.client, http.MethodPost, f.baseURL+path, `{"provider":"google"}`, "")
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("POST %s without a csrf token = %d, want %d", path, resp.StatusCode, http.StatusForbidden)
		}
	}

	if got := f.store.CountIdentities(); got != 0 {
		t.Fatalf("identities = %d, want 0 after refused requests", got)
	}
}

// TestALinkLoginAtTheCallbackLinksTheIdentityAndUnlinkRemovesIt runs the
// whole page: info, link start, the shared callback, unlink.
func TestALinkLoginAtTheCallbackLinksTheIdentityAndUnlinkRemovesIt(t *testing.T) {
	t.Parallel()

	f := newAccountFlow(t)

	before := f.info(t)
	if before.Login != testEmail || !before.HasPassword || !before.OIDC.Enabled || !before.OIDC.Unlink || before.OIDC.Linked {
		t.Fatalf("info before the link = %+v, want the password account, oidc on and nothing linked", before)
	}

	if len(before.OIDC.Providers) != 1 || before.OIDC.Providers[0].Name != "google" {
		t.Fatalf("info providers = %+v, want google alone", before.OIDC.Providers)
	}

	resp := f.finish(t, f.startLink(t), "google-subject-1", "linked@example.com")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/account?link=done" {
		t.Fatalf("callback = %d %q, want %d to /account?link=done",
			resp.StatusCode, resp.Header.Get("Location"), http.StatusSeeOther)
	}

	if got := f.store.CountUsers(); got != 1 {
		t.Fatalf("users = %d, want 1: a link must not create an account", got)
	}

	after := f.info(t)
	if !after.OIDC.Linked || len(after.OIDC.Identities) != 1 || after.OIDC.Identities[0].Provider != "google" {
		t.Fatalf("info after the link = %+v, want one google identity", after.OIDC)
	}

	// The browser still holds the session it linked with: a link starts
	// no session of its own.
	var me meResponse
	if err := json.NewDecoder(do(t, f.client, http.MethodGet, f.baseURL+"/api/v1/me", "", "").Body).Decode(&me); err != nil {
		t.Fatalf("decode /api/v1/me body: %v", err)
	}

	if me.UserID != f.me.UserID {
		t.Fatalf("session user after the link = %q, want %q", me.UserID, f.me.UserID)
	}

	handle := after.OIDC.Identities[0].ID

	if resp := f.unlink(t, handle, "not-the-password"); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("unlink with a wrong password = %d, want %d", resp.StatusCode, http.StatusForbidden)
	}

	if resp := f.unlink(t, uuid.NewString(), testPassword); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unlink of an unknown handle = %d, want %d", resp.StatusCode, http.StatusNotFound)
	}

	if got := f.store.CountIdentities(); got != 1 {
		t.Fatalf("identities = %d, want 1 after refused unlinks", got)
	}

	if resp := f.unlink(t, handle, testPassword); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("unlink = %d, want %d", resp.StatusCode, http.StatusNoContent)
	}

	if got := f.store.CountIdentities(); got != 0 {
		t.Fatalf("identities = %d, want 0 after the unlink", got)
	}
}

// TestASignInLoginAtTheCallbackLinksNothing: a sign-in that ends at the
// shared callback while a session exists is a sign-in. It never attaches
// the identity to the account already signed in.
func TestASignInLoginAtTheCallbackLinksNothing(t *testing.T) {
	t.Parallel()

	f := newAccountFlow(t)

	resp := f.finish(t, f.startSignIn(t), "google-subject-2", "other@example.com")
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("callback status = %d, want %d", resp.StatusCode, http.StatusSeeOther)
	}

	if loc := resp.Header.Get("Location"); loc == "/account?link=done" || loc == "/account?link=failed" {
		t.Fatalf("callback location = %q, want the sign-in's own landing", loc)
	}

	// The browser now holds the new account's session, so the store is
	// asked about the first account directly.
	linked, err := auth.NewOIDCLinks(f.store, nil).Linked(t.Context(), f.me.UserID)
	if err != nil {
		t.Fatalf("Linked() error = %v", err)
	}

	if linked {
		t.Fatal("a sign-in linked its identity to the account already signed in")
	}
}

// TestADisabledAccountCannotLink: the link finish refuses and the answer
// is the one fixed failure.
func TestADisabledAccountCannotLink(t *testing.T) {
	t.Parallel()

	f := newAccountFlow(t)
	target := f.startLink(t)

	id, err := uuid.Parse(f.me.UserID)
	if err != nil {
		t.Fatalf("parse the user id: %v", err)
	}

	user, ok := f.store.User(id)
	if !ok {
		t.Fatal("the signed in account is missing")
	}

	user.Status = storage.UserStatusDisabled
	f.store.SetUser(user)

	resp := f.finish(t, target, "google-subject-3", "disabled@example.com")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/account?link=failed" {
		t.Fatalf("callback = %d %q, want %d to /account?link=failed",
			resp.StatusCode, resp.Header.Get("Location"), http.StatusSeeOther)
	}

	if got := f.store.CountIdentities(); got != 0 {
		t.Fatalf("identities = %d, want 0 for a disabled account", got)
	}
}

// TestUnlinkWhileTheHashSlotIsHeldIsAnswered503: the unlink checks the
// password through govue's hasher under internal/auth's slot, so a full
// slot sheds it like a login, never as a wrong password. Not parallel:
// it holds the process-wide slot.
func TestUnlinkWhileTheHashSlotIsHeldIsAnswered503(t *testing.T) {
	serial(t)

	f := newAccountFlow(t)

	release, err := auth.HoldHashSlot(t.Context())
	if err != nil {
		t.Fatalf("HoldHashSlot() error = %v", err)
	}
	t.Cleanup(release)

	if resp := f.unlink(t, uuid.NewString(), testPassword); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("unlink with the slot held = %d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
	}

	release()

	if resp := f.unlink(t, uuid.NewString(), testPassword); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unlink after the release = %d, want %d", resp.StatusCode, http.StatusNotFound)
	}
}

// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/httpapi"
	"github.com/ostendorf-cloud/calbridge/internal/mirror"
	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/provider/google"
	"github.com/ostendorf-cloud/calbridge/internal/provider/microsoft"
	"github.com/ostendorf-cloud/calbridge/internal/storage"
	"github.com/ostendorf-cloud/calbridge/internal/storage/storagetest"
)

// fakeConnections stands in for the mirror service's connection side.
type fakeConnections struct {
	mu sync.Mutex

	authErr       error
	connectErr    error
	disconnectErr error

	// noVerifier makes NewVerifier hand out an empty verifier, which the
	// real connector's AuthURL refuses. It is how a test reaches a flow
	// whose signed cookie carries no verifier.
	noVerifier bool

	issued           int
	states           []string
	authVerifiers    []string
	connectUsers     []uuid.UUID
	connectCodes     []string
	connectVerifiers []string
	disconnected     []uuid.UUID

	// authProviders and connectProviders record which provider each call
	// named, so a test sees a route reach the right connector.
	authProviders    []provider.ID
	connectProviders []provider.ID
}

func (f *fakeConnections) NewVerifier(provider.ID) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.noVerifier {
		return "", nil
	}

	f.issued++

	return fmt.Sprintf("verifier-%d", f.issued), nil
}

func (f *fakeConnections) AuthURL(id provider.ID, state, verifier string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.authErr != nil {
		return "", f.authErr
	}

	f.authProviders = append(f.authProviders, id)
	f.states = append(f.states, state)
	f.authVerifiers = append(f.authVerifiers, verifier)

	return "https://consent.example.com/auth?state=" + url.QueryEscape(state), nil
}

func (f *fakeConnections) Connect(
	_ context.Context,
	id provider.ID,
	userID uuid.UUID,
	code, verifier string,
) (storage.Connection, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.connectProviders = append(f.connectProviders, id)
	f.connectUsers = append(f.connectUsers, userID)
	f.connectCodes = append(f.connectCodes, code)
	f.connectVerifiers = append(f.connectVerifiers, verifier)

	return storage.Connection{ID: uuid.New()}, f.connectErr
}

func (f *fakeConnections) Disconnect(_ context.Context, _, connectionID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.disconnected = append(f.disconnected, connectionID)

	return f.disconnectErr
}

func (f *fakeConnections) lastState(t *testing.T) string {
	t.Helper()

	f.mu.Lock()
	defer f.mu.Unlock()

	if len(f.states) == 0 {
		t.Fatal("no consent address was asked for")
	}

	return f.states[len(f.states)-1]
}

func (f *fakeConnections) connects() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return len(f.connectCodes)
}

// connectionHarness is a handler pair with the connection routes mounted.
type connectionHarness struct {
	baseURL string
	store   *storagetest.Store
	fake    *fakeConnections
	logs    *logBuffer
	owner   *testSession
}

func newConnectionHarness(t *testing.T) *connectionHarness {
	t.Helper()

	var logs logBuffer

	fake := &fakeConnections{}

	deps := testDeps(t)
	deps.AllowPlainHTTP = true
	deps.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	deps.Connections = fake

	store := testStore(t, deps)
	_, baseURL := testClient(t, build(t, deps))
	owner := signIn(t, store, baseURL, testEmail)

	// The signed-in client follows no redirect, so the callback's own
	// answer is what a test reads.
	owner.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	return &connectionHarness{baseURL: baseURL, store: store, fake: fake, logs: &logs, owner: owner}
}

// start runs the start route and returns the state of the flow it began.
func (h *connectionHarness) start(t *testing.T) string {
	t.Helper()

	resp := do(t, h.owner.client, http.MethodPost, h.baseURL+httpapi.GoogleConnectionStartPath, "", h.owner.csrf)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("start status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	return h.fake.lastState(t)
}

func (h *connectionHarness) callback(t *testing.T, client *http.Client, query url.Values) *http.Response {
	t.Helper()

	return do(t, client, http.MethodGet, h.baseURL+httpapi.GoogleConnectionCallbackPath+"?"+query.Encode(), "", "")
}

// startMicrosoft is start for the Microsoft route.
func (h *connectionHarness) startMicrosoft(t *testing.T) string {
	t.Helper()

	resp := do(t, h.owner.client, http.MethodPost, h.baseURL+httpapi.MicrosoftConnectionStartPath, "", h.owner.csrf)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("start status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	return h.fake.lastState(t)
}

// callbackMicrosoft is callback for the Microsoft route.
func (h *connectionHarness) callbackMicrosoft(t *testing.T, query url.Values) *http.Response {
	t.Helper()

	return do(t, h.owner.client, http.MethodGet, h.baseURL+httpapi.MicrosoftConnectionCallbackPath+"?"+query.Encode(), "", "")
}

func TestMicrosoftConnection(t *testing.T) {
	serial(t)

	t.Run("each route reaches the connector of its own provider", func(t *testing.T) {
		h := newConnectionHarness(t)

		state := h.startMicrosoft(t)
		wantRedirect(t, h.callbackMicrosoft(t, url.Values{"state": {state}, "code": {"the-code"}}), "connected")

		if len(h.fake.authProviders) != 1 || h.fake.authProviders[0] != microsoft.ID ||
			len(h.fake.connectProviders) != 1 || h.fake.connectProviders[0] != microsoft.ID {
			t.Errorf("consent saw %v and the exchange %v, want the Microsoft connector at both",
				h.fake.authProviders, h.fake.connectProviders)
		}

		state = h.start(t)
		wantRedirect(t, h.callback(t, h.owner.client, url.Values{"state": {state}, "code": {"the-code"}}), "connected")

		if last := h.fake.connectProviders[len(h.fake.connectProviders)-1]; last != google.ID {
			t.Errorf("the Google route reached the %q connector", last)
		}
	})

	t.Run("a flow one provider started is refused at the other's callback", func(t *testing.T) {
		h := newConnectionHarness(t)

		state := h.start(t)
		wantRedirect(t, h.callbackMicrosoft(t, url.Values{"state": {state}, "code": {"c"}}), "failed")

		state = h.startMicrosoft(t)
		wantRedirect(t, h.callback(t, h.owner.client, url.Values{"state": {state}, "code": {"c"}}), "failed")

		if got := h.fake.connects(); got != 0 {
			t.Errorf("Connect ran %d times, want none", got)
		}
	})

	t.Run("a provider with no connector answers not found at its start route", func(t *testing.T) {
		h := newConnectionHarness(t)
		h.fake.authErr = mirror.ErrNoOAuth

		resp := do(t, h.owner.client, http.MethodPost, h.baseURL+httpapi.MicrosoftConnectionStartPath, "", h.owner.csrf)
		if got := readRefusal(t, resp).status; got != http.StatusNotFound {
			t.Errorf("status = %d, want %d", got, http.StatusNotFound)
		}
	})
}

func wantRedirect(t *testing.T, resp *http.Response, outcome string) {
	t.Helper()

	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusSeeOther)
	}

	if got, want := resp.Header.Get("Location"), "/?connection="+outcome; got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}
}

func TestStartConnection(t *testing.T) {
	serial(t)

	t.Run("answers the consent address for the state it signed", func(t *testing.T) {
		h := newConnectionHarness(t)

		resp := do(t, h.owner.client, http.MethodPost, h.baseURL+httpapi.GoogleConnectionStartPath, "", h.owner.csrf)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
		}

		var body struct {
			URL string `json:"url"`
		}

		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("decode the body: %v", err)
		}

		state := h.fake.lastState(t)
		if state == "" || !strings.Contains(body.URL, url.QueryEscape(state)) {
			t.Errorf("url = %q, want it to carry the state %q", body.URL, state)
		}
	})

	t.Run("every flow gets a fresh state", func(t *testing.T) {
		h := newConnectionHarness(t)

		if first, second := h.start(t), h.start(t); first == second {
			t.Errorf("two flows share the state %q", first)
		}
	})

	t.Run("the consent address is built from a verifier", func(t *testing.T) {
		h := newConnectionHarness(t)
		h.start(t)

		if len(h.fake.authVerifiers) != 1 || h.fake.authVerifiers[0] == "" {
			t.Errorf("AuthURL saw verifiers %v, want one non empty verifier", h.fake.authVerifiers)
		}
	})

	t.Run("needs a session", func(t *testing.T) {
		h := newConnectionHarness(t)

		resp := do(t, cookielessClient(t), http.MethodPost, h.baseURL+httpapi.GoogleConnectionStartPath, "", "")
		if got := readRefusal(t, resp).status; got != http.StatusUnauthorized {
			t.Errorf("status = %d, want %d", got, http.StatusUnauthorized)
		}
	})

	t.Run("needs the CSRF token", func(t *testing.T) {
		h := newConnectionHarness(t)

		resp := do(t, h.owner.client, http.MethodPost, h.baseURL+httpapi.GoogleConnectionStartPath, "", "")
		if got := readRefusal(t, resp).status; got != http.StatusForbidden {
			t.Errorf("status = %d, want %d", got, http.StatusForbidden)
		}
	})

	t.Run("a deployment without a connector answers not found", func(t *testing.T) {
		h := newConnectionHarness(t)
		h.fake.authErr = mirror.ErrNoOAuth

		resp := do(t, h.owner.client, http.MethodPost, h.baseURL+httpapi.GoogleConnectionStartPath, "", h.owner.csrf)
		if got := readRefusal(t, resp).status; got != http.StatusNotFound {
			t.Errorf("status = %d, want %d", got, http.StatusNotFound)
		}
	})
}

func TestConnectionCallback(t *testing.T) {
	serial(t)

	t.Run("finishes the flow for the session user", func(t *testing.T) {
		h := newConnectionHarness(t)
		state := h.start(t)

		resp := h.callback(t, h.owner.client, url.Values{"state": {state}, "code": {"the-code"}})
		wantRedirect(t, resp, "connected")

		if len(h.fake.connectUsers) != 1 || h.fake.connectUsers[0] != h.owner.userID || h.fake.connectCodes[0] != "the-code" {
			t.Errorf("Connect saw users %v and codes %v, want the session user and the code",
				h.fake.connectUsers, h.fake.connectCodes)
		}
	})

	t.Run("the exchange carries the verifier the consent address was built from", func(t *testing.T) {
		h := newConnectionHarness(t)
		state := h.start(t)

		wantRedirect(t, h.callback(t, h.owner.client, url.Values{"state": {state}, "code": {"the-code"}}), "connected")

		if len(h.fake.authVerifiers) != 1 || len(h.fake.connectVerifiers) != 1 {
			t.Fatalf("saw verifiers %v at start and %v at the exchange, want one each",
				h.fake.authVerifiers, h.fake.connectVerifiers)
		}

		if h.fake.authVerifiers[0] == "" || h.fake.connectVerifiers[0] != h.fake.authVerifiers[0] {
			t.Errorf("exchange verifier = %q, want the start's %q", h.fake.connectVerifiers[0], h.fake.authVerifiers[0])
		}
	})

	t.Run("a flow without a verifier in its cookie is refused", func(t *testing.T) {
		h := newConnectionHarness(t)
		h.fake.noVerifier = true
		state := h.start(t)

		wantRedirect(t, h.callback(t, h.owner.client, url.Values{"state": {state}, "code": {"the-code"}}), "failed")

		if got := h.fake.connects(); got != 0 {
			t.Errorf("Connect ran %d times, want none", got)
		}
	})

	t.Run("a flow is good for one callback", func(t *testing.T) {
		h := newConnectionHarness(t)
		state := h.start(t)
		query := url.Values{"state": {state}, "code": {"the-code"}}

		wantRedirect(t, h.callback(t, h.owner.client, query), "connected")
		wantRedirect(t, h.callback(t, h.owner.client, query), "failed")

		if got := h.fake.connects(); got != 1 {
			t.Errorf("Connect ran %d times, want once", got)
		}
	})

	t.Run("a wrong state is refused", func(t *testing.T) {
		h := newConnectionHarness(t)
		h.start(t)

		wantRedirect(t, h.callback(t, h.owner.client, url.Values{"state": {"forged"}, "code": {"c"}}), "failed")

		if got := h.fake.connects(); got != 0 {
			t.Errorf("Connect ran %d times, want none", got)
		}
	})

	t.Run("a missing state is refused", func(t *testing.T) {
		h := newConnectionHarness(t)
		h.start(t)

		wantRedirect(t, h.callback(t, h.owner.client, url.Values{"code": {"c"}}), "failed")

		if got := h.fake.connects(); got != 0 {
			t.Errorf("Connect ran %d times, want none", got)
		}
	})

	t.Run("a callback without a flow in flight is refused", func(t *testing.T) {
		h := newConnectionHarness(t)

		wantRedirect(t, h.callback(t, h.owner.client, url.Values{"state": {"x"}, "code": {"c"}}), "failed")

		if got := h.fake.connects(); got != 0 {
			t.Errorf("Connect ran %d times, want none", got)
		}
	})

	t.Run("a flow another user started is refused", func(t *testing.T) {
		h := newConnectionHarness(t)
		state := h.start(t)

		// The other user's browser carries the flow cookie of the first
		// one, as if it had been planted. Its own session is what the
		// callback takes the user from.
		other := signIn(t, h.store, h.baseURL, "other@example.com")
		other.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

		base, err := url.Parse(h.baseURL)
		if err != nil {
			t.Fatalf("parse the base url: %v", err)
		}

		// Only the flow cookie moves over. The session cookie shares its
		// jar entry with the first user's, so copying it would sign the
		// second browser in as the first.
		for _, cookie := range h.owner.client.Jar.Cookies(base) {
			if strings.Contains(cookie.Name, "login") {
				other.client.Jar.SetCookies(base, []*http.Cookie{cookie})
			}
		}

		resp := h.callback(t, other.client, url.Values{"state": {state}, "code": {"c"}})
		wantRedirect(t, resp, "failed")

		if got := h.fake.connects(); got != 0 {
			t.Errorf("Connect ran %d times, want none", got)
		}
	})

	t.Run("a person who declined is told so and nothing is stored", func(t *testing.T) {
		h := newConnectionHarness(t)
		state := h.start(t)

		wantRedirect(t, h.callback(t, h.owner.client, url.Values{"state": {state}, "error": {"access_denied"}}), "denied")

		if got := h.fake.connects(); got != 0 {
			t.Errorf("Connect ran %d times, want none", got)
		}
	})

	t.Run("an empty code is refused", func(t *testing.T) {
		h := newConnectionHarness(t)
		state := h.start(t)

		wantRedirect(t, h.callback(t, h.owner.client, url.Values{"state": {state}}), "failed")

		if got := h.fake.connects(); got != 0 {
			t.Errorf("Connect ran %d times, want none", got)
		}
	})

	t.Run("a consent that granted too little has its own outcome", func(t *testing.T) {
		h := newConnectionHarness(t)
		h.fake.connectErr = fmt.Errorf("scope: %w", mirror.ErrConsentIncomplete)
		state := h.start(t)

		wantRedirect(t, h.callback(t, h.owner.client, url.Values{"state": {state}, "code": {"c"}}), "consent")
	})

	t.Run("a failure is logged by reason and carries no provider text", func(t *testing.T) {
		h := newConnectionHarness(t)
		h.fake.connectErr = leakyProviderError(provider.ErrCredentialRejected)
		state := h.start(t)

		resp := h.callback(t, h.owner.client, url.Values{"state": {state}, "code": {"c"}})
		wantRedirect(t, resp, "failed")

		got := h.logs.String()
		if !strings.Contains(got, "reason=credential_refused") {
			t.Errorf("the log lacks the reason:\n%s", got)
		}

		requireNoProviderText(t, h.logs)
	})

	t.Run("the redirect never carries what the provider said", func(t *testing.T) {
		h := newConnectionHarness(t)
		state := h.start(t)

		resp := h.callback(t, h.owner.client, url.Values{
			"state": {state}, "error": {"access_denied"}, "error_description": {"secret text"},
		})

		if got := resp.Header.Get("Location"); strings.Contains(got, "secret") {
			t.Errorf("Location = %q, want a fixed outcome", got)
		}
	})
}

func TestDeleteConnection(t *testing.T) {
	serial(t)

	t.Run("removes the connection", func(t *testing.T) {
		h := newConnectionHarness(t)
		id := uuid.New()

		resp := do(t, h.owner.client, http.MethodDelete, h.baseURL+"/api/v1/connections/"+id.String(), "", h.owner.csrf)
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusNoContent)
		}

		if len(h.fake.disconnected) != 1 || h.fake.disconnected[0] != id {
			t.Errorf("disconnected = %v, want [%s]", h.fake.disconnected, id)
		}
	})

	t.Run("answers the same for an unknown and an invalid id", func(t *testing.T) {
		h := newConnectionHarness(t)
		h.fake.disconnectErr = fmt.Errorf("claim: %w", storage.ErrNotFound)

		unknown := readRefusal(t, do(t, h.owner.client, http.MethodDelete,
			h.baseURL+"/api/v1/connections/"+uuid.NewString(), "", h.owner.csrf))
		invalid := readRefusal(t, do(t, h.owner.client, http.MethodDelete,
			h.baseURL+"/api/v1/connections/not-an-id", "", h.owner.csrf))

		if unknown.status != http.StatusNotFound || unknown != invalid {
			t.Errorf("unknown = %+v, invalid = %+v, want the same 404", unknown, invalid)
		}
	})

	t.Run("a connection in use answers 409", func(t *testing.T) {
		h := newConnectionHarness(t)
		h.fake.disconnectErr = fmt.Errorf("claim: %w", mirror.ErrConnectionInUse)

		resp := do(t, h.owner.client, http.MethodDelete, h.baseURL+"/api/v1/connections/"+uuid.NewString(), "", h.owner.csrf)
		if got := readRefusal(t, resp).status; got != http.StatusConflict {
			t.Errorf("status = %d, want %d", got, http.StatusConflict)
		}
	})

	t.Run("a provider failure answers 502 and logs no provider text", func(t *testing.T) {
		h := newConnectionHarness(t)
		h.fake.disconnectErr = leakyProviderError(provider.ErrCredentialRejected)

		resp := do(t, h.owner.client, http.MethodDelete, h.baseURL+"/api/v1/connections/"+uuid.NewString(), "", h.owner.csrf)
		if got := readRefusal(t, resp).status; got != http.StatusInternalServerError {
			t.Errorf("status = %d, want %d", got, http.StatusInternalServerError)
		}

		if got := h.logs.String(); !strings.Contains(got, "delete connection: credential_refused") {
			t.Errorf("the log names no step and reason:\n%s", got)
		}

		requireNoProviderText(t, h.logs)
	})

	t.Run("needs a session", func(t *testing.T) {
		h := newConnectionHarness(t)

		resp := do(t, cookielessClient(t), http.MethodDelete, h.baseURL+"/api/v1/connections/"+uuid.NewString(), "", "")
		if got := readRefusal(t, resp).status; got != http.StatusUnauthorized {
			t.Errorf("status = %d, want %d", got, http.StatusUnauthorized)
		}

		if len(h.fake.disconnected) != 0 {
			t.Errorf("disconnected = %v, want none", h.fake.disconnected)
		}
	})

	t.Run("needs the CSRF token", func(t *testing.T) {
		h := newConnectionHarness(t)

		resp := do(t, h.owner.client, http.MethodDelete, h.baseURL+"/api/v1/connections/"+uuid.NewString(), "", "")
		if got := readRefusal(t, resp).status; got != http.StatusForbidden {
			t.Errorf("status = %d, want %d", got, http.StatusForbidden)
		}

		if len(h.fake.disconnected) != 0 {
			t.Errorf("disconnected = %v, want none", h.fake.disconnected)
		}
	})
}

func TestConnectionRoutesAreAbsentWithoutConnections(t *testing.T) {
	t.Parallel()

	deps := testDeps(t)
	_, baseURL := testClient(t, build(t, deps))

	client := newCookieClient(t)

	for _, route := range []struct{ method, path string }{
		{http.MethodPost, httpapi.GoogleConnectionStartPath},
		{http.MethodGet, httpapi.GoogleConnectionCallbackPath},
		{http.MethodDelete, "/api/v1/connections/" + uuid.NewString()},
	} {
		resp := do(t, client, route.method, baseURL+route.path, "", "")
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusSeeOther {
			t.Errorf("%s %s answered %d, want the route not mounted", route.method, route.path, resp.StatusCode)
		}
	}
}

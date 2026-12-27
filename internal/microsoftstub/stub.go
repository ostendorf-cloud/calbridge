// SPDX-License-Identifier: Elastic-2.0

// Package microsoftstub is a fake Microsoft identity platform and Microsoft Graph for local runs
// and tests of the Microsoft 365 connector. It signs in anyone who types an e-mail address and
// keeps events in memory, so it never runs in production. The command cmd/microsoft-stub serves
// it.
package microsoftstub

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	codeTTL = 5 * time.Minute
	// defaultScope answers a token request that names no scope.
	defaultScope = "offline_access User.Read Calendars.ReadWrite"
)

// Stub is a fake Microsoft identity platform and Microsoft Graph for local runs and tests. It
// signs in anyone who types an e-mail address. It never runs in production.
type Stub struct {
	// graphURL is the Graph base as the API sees it. Links in answers are built from it.
	graphURL     string
	clientID     string
	clientSecret string
	redirectURIs []string
	now          func() time.Time

	mu      sync.Mutex
	codes   map[string]grant
	refresh map[string]grant
	access  map[string]string
	// events are by e-mail address, calendar and event ID.
	events map[calendarKey]map[string]Event
	// more are the calendars of a person beside the two everybody has.
	more map[string][]string
}

// grant is what a code or a refresh token stands for.
type grant struct {
	email       string
	scope       string
	challenge   string
	redirectURI string
	expires     time.Time
}

// New returns a stub. graphURL is the Graph base as the API sees it.
func New(graphURL, clientID, secret string, redirectURIs []string) *Stub {
	return &Stub{
		graphURL: graphURL, clientID: clientID, clientSecret: secret, redirectURIs: redirectURIs,
		now: time.Now, codes: map[string]grant{}, refresh: map[string]grant{}, access: map[string]string{},
		events: map[calendarKey]map[string]Event{}, more: map[string][]string{},
	}
}

// Handler serves the sign-in, Graph and the control routes of the tests under /stub/.
func (s *Stub) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /{tenant}/oauth2/v2.0/authorize", s.showForm)
	mux.HandleFunc("POST /{tenant}/oauth2/v2.0/authorize", s.approve)
	mux.HandleFunc("POST /{tenant}/oauth2/v2.0/token", s.token)
	mux.HandleFunc("GET /v1.0/me", s.graph(s.me))
	mux.HandleFunc("GET /v1.0/me/calendars", s.graph(s.calendars))
	mux.HandleFunc("GET /v1.0/me/calendars/{id}/calendarView/delta", s.graph(s.delta))
	mux.HandleFunc("POST /v1.0/me/calendars/{id}/events", s.graph(s.createEvent))
	mux.HandleFunc("PATCH /v1.0/me/calendars/{id}/events/{event}", s.graph(s.updateEvent))
	mux.HandleFunc("DELETE /v1.0/me/calendars/{id}/events/{event}", s.graph(s.deleteEvent))
	mux.HandleFunc("POST /v1.0/$batch", s.graph(s.batch))
	mux.HandleFunc("GET /stub/{email}/calendars/{id}/events", s.listStub)
	mux.HandleFunc("POST /stub/{email}/calendars/{id}/events", s.putStub)
	mux.HandleFunc("DELETE /stub/{email}/calendars/{id}/events/{event}", s.deleteStub)
	return mux
}

// request holds the parameters of an authorization request.
type request struct {
	ClientID, RedirectURI, State, Scope, Challenge string
}

// check validates the parameters of an authorization request.
func (s *Stub) check(p url.Values) (request, string) {
	r := request{
		ClientID: p.Get("client_id"), RedirectURI: p.Get("redirect_uri"), State: p.Get("state"),
		Scope: p.Get("scope"), Challenge: p.Get("code_challenge"),
	}
	switch {
	case r.ClientID != s.clientID:
		return r, "unknown client_id"
	case !slices.Contains(s.redirectURIs, r.RedirectURI):
		return r, "redirect_uri is not registered"
	case p.Get("response_type") != "code":
		return r, "response_type must be code"
	case r.State == "":
		return r, "state is required"
	case p.Get("code_challenge_method") != "S256" || r.Challenge == "":
		return r, "code_challenge_method must be S256"
	}
	return r, ""
}

var formPage = template.Must(template.New("form").Parse(`<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Microsoft stub</title>
<style>body{font:16px/1.5 system-ui,sans-serif;max-width:24rem;margin:4rem auto;padding:0 1rem}label,input,button{display:block;width:100%;box-sizing:border-box;margin:.5rem 0;font:inherit}input,button{padding:.5rem}</style></head>
<body>
<h1>Sign in with Microsoft (stub)</h1>
<p>This is a stand-in for Microsoft 365, for local use and tests. Type any e-mail address.</p>
<form method="post">
<input type="hidden" name="client_id" value="{{.ClientID}}">
<input type="hidden" name="redirect_uri" value="{{.RedirectURI}}">
<input type="hidden" name="response_type" value="code">
<input type="hidden" name="state" value="{{.State}}">
<input type="hidden" name="scope" value="{{.Scope}}">
<input type="hidden" name="code_challenge" value="{{.Challenge}}">
<input type="hidden" name="code_challenge_method" value="S256">
<label for="email">E-mail address</label>
<input id="email" name="email" type="email" autocomplete="email" required>
<button type="submit">Sign in</button>
</form>
</body></html>
`))

func (s *Stub) showForm(w http.ResponseWriter, r *http.Request) {
	req, bad := s.check(r.URL.Query())
	if bad != "" {
		http.Error(w, bad, http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self' *; frame-ancestors 'none'")
	_ = formPage.Execute(w, req)
}

func (s *Stub) approve(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	req, bad := s.check(r.PostForm)
	email := strings.ToLower(strings.TrimSpace(r.PostForm.Get("email")))
	switch {
	case bad != "":
		http.Error(w, bad, http.StatusBadRequest)
		return
	case !strings.Contains(email, "@") || len(email) > 254:
		http.Error(w, "an e-mail address is required", http.StatusBadRequest)
		return
	}
	code := randomHex(16)
	s.mu.Lock()
	s.codes[code] = grant{
		email: email, scope: req.Scope, challenge: req.Challenge, redirectURI: req.RedirectURI,
		expires: s.now().Add(codeTTL),
	}
	s.mu.Unlock()

	u, _ := url.Parse(req.RedirectURI)
	q := u.Query()
	q.Set("code", code)
	q.Set("state", req.State)
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusSeeOther)
}

func (s *Stub) token(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if err := r.ParseForm(); err != nil {
		tokenError(w, "invalid_request")
		return
	}
	id, secret := r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	if u, p, ok := r.BasicAuth(); ok {
		id, secret = u, p
	}
	if id != s.clientID || subtle.ConstantTimeCompare([]byte(secret), []byte(s.clientSecret)) != 1 {
		tokenError(w, "invalid_client")
		return
	}
	var g grant
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		// A code works once, whatever the rest of the request says.
		s.mu.Lock()
		var ok bool
		g, ok = s.codes[r.PostForm.Get("code")]
		delete(s.codes, r.PostForm.Get("code"))
		s.mu.Unlock()
		if !ok || !s.now().Before(g.expires) || g.redirectURI != r.PostForm.Get("redirect_uri") ||
			!pkceMatches(g.challenge, r.PostForm.Get("code_verifier")) {
			tokenError(w, "invalid_grant")
			return
		}
	case "refresh_token":
		s.mu.Lock()
		var ok bool
		g, ok = s.refresh[r.PostForm.Get("refresh_token")]
		s.mu.Unlock()
		if !ok {
			tokenError(w, "invalid_grant")
			return
		}
	default:
		tokenError(w, "unsupported_grant_type")
		return
	}
	// The answer holds the scope that was asked for, like Microsoft.
	scope := strings.TrimSpace(r.PostForm.Get("scope"))
	if scope == "" {
		scope = g.scope
	}
	if scope == "" {
		scope = defaultScope
	}
	g.scope = scope
	access, refresh := randomHex(16), randomHex(16)
	s.mu.Lock()
	s.access[access] = g.email
	s.refresh[refresh] = g
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token": access, "refresh_token": refresh, "token_type": "Bearer", "expires_in": 3600,
		"scope": scope,
	})
}

func tokenError(w http.ResponseWriter, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code, "error_description": code})
}

// pkceMatches checks a code verifier against the S256 challenge.
func pkceMatches(challenge, verifier string) bool {
	if verifier == "" {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	got := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(got), []byte(challenge)) == 1
}

// graph wraps a Graph handler: the bearer token must be one the stub issued. The handler gets
// the e-mail address of the person it belongs to.
func (s *Stub) graph(next func(w http.ResponseWriter, r *http.Request, email string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		s.mu.Lock()
		email, known := s.access[token]
		s.mu.Unlock()
		if !ok || !known {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"InvalidAuthenticationToken","message":"The access token is not valid."}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		next(w, r, email)
	}
}

func (s *Stub) me(w http.ResponseWriter, _ *http.Request, email string) {
	sum := sha256.Sum256([]byte(email))
	_ = json.NewEncoder(w).Encode(map[string]string{
		"id": hex.EncodeToString(sum[:16]), "mail": email, "userPrincipalName": email,
	})
}

// calendars answers the same two calendars for everybody: their own one and one they can only
// read, like a calendar of holidays that has no owner of their address.
func (s *Stub) calendars(w http.ResponseWriter, _ *http.Request, email string) {
	list := []map[string]any{
		{
			"id": "calendar", "name": "Calendar", "hexColor": "#0078d4", "canEdit": true,
			"isDefaultCalendar": true, "owner": map[string]string{"address": email},
		},
		{
			"id": "holidays", "name": "Holidays", "hexColor": "#107c10", "canEdit": false,
		},
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range s.more[email] {
		list = append(list, map[string]any{
			"id": id, "name": id, "hexColor": "#8764b8", "canEdit": true, "owner": map[string]string{"address": email},
		})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"value": list})
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("random: %v", err))
	}
	return hex.EncodeToString(b)
}

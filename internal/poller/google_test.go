// SPDX-License-Identifier: Elastic-2.0

package poller_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/calendar"
	"github.com/ostendorf-cloud/calbridge/internal/connector/google"
)

// googleFake is a Google that answers the token endpoint and the calendar API.
type googleFake struct {
	mu          sync.Mutex
	tokenCalls  int
	tokenStatus int
	tokenBody   string
	eventCalls  []string
}

func (g *googleFake) handler(t *testing.T) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		defer g.mu.Unlock()
		switch {
		case r.URL.Path == "/token":
			g.tokenCalls++
			w.WriteHeader(g.tokenStatus)
			_, _ = w.Write([]byte(g.tokenBody))
		case strings.HasSuffix(r.URL.Path, "/calendarList"):
			_, _ = w.Write([]byte(`{"items":[{"id":"anna@example.org","summary":"Anna","accessRole":"owner","primary":true}]}`))
		case strings.HasSuffix(r.URL.Path, "/events"):
			g.eventCalls = append(g.eventCalls, r.URL.RawQuery)
			_, _ = w.Write([]byte(`{"nextSyncToken":"google-sync-token","items":[
				{"id":"e1","status":"confirmed","summary":"Dinner with Anna","location":"Home","start":{"dateTime":"` + start.Add(48*time.Hour).Format(time.RFC3339) + `"},"end":{"dateTime":"` + start.Add(49*time.Hour).Format(time.RFC3339) + `"}}]}`))
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
		}
	}
}

func realGoogle(srv *httptest.Server, now func() time.Time) *google.Provider {
	return &google.Provider{
		ClientID: "client", ClientSecret: "secret",
		AuthURL: srv.URL + "/auth", TokenURL: srv.URL + "/token", UserinfoURL: srv.URL + "/userinfo",
		CalendarURL: srv.URL + "/calendar/v3", HTTP: srv.Client(),
		Sleep:  func(context.Context, time.Duration) error { return nil },
		Jitter: func() float64 { return 0.5 }, Now: now,
	}
}

func TestExpiredRefreshTokenNeedsAttention(t *testing.T) {
	// The Testing status of a Google app: the refresh token dies after seven days and the token
	// endpoint answers invalid_grant.
	e := newEnv(t, ring(t, "a", "a"))
	g := &googleFake{tokenStatus: 400, tokenBody: //nolint:gosec // A test answer, not a credential.
	`{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`}
	srv := httptest.NewServer(g.handler(t))
	t.Cleanup(srv.Close)
	grant := e.grant(t, e.Store, "google", "sub-1", "access-1")
	e.Clock.Advance(2 * time.Hour) // The access token has expired.
	p := e.poller(providers(realGoogle(srv, e.Clock.Now)))

	p.Tick(t.Context())

	got, err := e.Store.GetGrant(t.Context(), e.Org, grant)
	if err != nil || got.Status != calendar.StatusNeedsAttention || got.StatusReason != "reauthorize" {
		t.Fatalf("grant = %+v, %v", got, err)
	}
	e.Clock.Advance(interval)
	p.Tick(t.Context())
	if g.tokenCalls != 1 || len(g.eventCalls) != 0 {
		t.Errorf("token calls = %d, event calls = %d: the next tick must skip the grant", g.tokenCalls, len(g.eventCalls))
	}
	if strings.Contains(e.Logs.String(), "expired or revoked") {
		t.Errorf("the log holds provider text:\n%s", e.Logs.String())
	}
}

func TestRealGoogleProviderPass(t *testing.T) {
	e := newEnv(t, ring(t, "a", "a"))
	g := &googleFake{tokenStatus: 200, tokenBody: `{"access_token":"fresh","expires_in":3600}`}
	srv := httptest.NewServer(g.handler(t))
	t.Cleanup(srv.Close)
	grant := e.grant(t, e.Store, "google", "sub-1", "access-1")
	e.Clock.Advance(2 * time.Hour) // Expired: the poller refreshes first.
	p := e.poller(providers(realGoogle(srv, e.Clock.Now)))

	p.Tick(t.Context())
	e.Clock.Advance(interval)
	p.Tick(t.Context())

	s := e.states(t, grant)["anna@example.org"]
	if !s.Tracked || s.LastSynced == nil || s.Events != 1 || s.LastError != nil {
		t.Errorf("state = %+v", s)
	}
	if len(g.eventCalls) != 2 || !strings.Contains(g.eventCalls[0], "timeMin=") || !strings.Contains(g.eventCalls[1], "syncToken=google-sync-token") ||
		strings.Contains(g.eventCalls[1], "timeMin") {
		t.Errorf("event calls = %v", g.eventCalls)
	}
	for _, leak := range []string{"Dinner with Anna", "google-sync-token", "fresh"} {
		if strings.Contains(e.dumpAll(t), leak) || strings.Contains(e.Logs.String(), leak) {
			t.Errorf("%q is stored or logged in clear", leak)
		}
	}
}

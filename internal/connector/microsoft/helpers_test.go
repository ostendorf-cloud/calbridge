// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

var testNow = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

// fake runs a Graph and login server on one address and a provider that talks to it.
type fake struct {
	srv *httptest.Server
	p   *Provider

	mu     sync.Mutex
	sleeps []time.Duration
}

func newFake(t *testing.T, handler http.HandlerFunc) *fake {
	t.Helper()
	f := &fake{}
	f.srv = httptest.NewServer(handler)
	t.Cleanup(f.srv.Close)
	f.p = &Provider{
		ClientID:     "client",
		ClientSecret: "client-secret",
		Tenant:       "contoso",
		RedirectURL:  "http://localhost:8765/callback",
		LoginURL:     f.srv.URL + "/login",
		GraphURL:     f.srv.URL + "/v1.0",
		HTTP:         f.srv.Client(),
		Sleep: func(_ context.Context, d time.Duration) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.sleeps = append(f.sleeps, d)
			return nil
		},
		Jitter: func() float64 { return 0.5 },
		Now:    func() time.Time { return testNow },
	}
	return f
}

func (f *fake) slept() []time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]time.Duration(nil), f.sleeps...)
}

func cred() connector.Credential {
	return connector.Credential{AccessToken: "access", RefreshToken: "refresh", Expiry: testNow.Add(time.Hour)}
}

func code(t *testing.T, err error) connector.Code {
	t.Helper()
	if err == nil {
		t.Fatal("error = nil, want a connector error")
	}
	c := connector.CodeOf(err)
	if c == "" {
		t.Fatalf("error %v is not a connector error", err)
	}
	return c
}

// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package microsoft_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ostendorf-cloud/calbridge/internal/provider/microsoft"
)

// The other tests replace the HTTP client, so its redirect policy and the
// bound on a response body never run in them. These tests keep the
// production client and replace only its transport, so the policy under
// test is the one the service runs with.

// transportFunc is an http.RoundTripper made of a function.
type transportFunc func(req *http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// viaTransport serves a fakeServer's answers as an http.RoundTripper.
type viaTransport struct{ s *fakeServer }

func (v viaTransport) RoundTrip(req *http.Request) (*http.Response, error) { return v.s.Do(req) }

// newProductionConnector returns a connector with the production HTTP client
// in front of the transport, and a credential for it.
func newProductionConnector(t *testing.T, rt http.RoundTripper) (*microsoft.Connector, microsoft.Credential) {
	t.Helper()

	cred, err := microsoft.NewCredential("conn-1", testRefresh)
	if err != nil {
		t.Fatalf("new credential: %v", err)
	}
	c := microsoft.NewWithTransport(rt,
		microsoft.WithOAuth(microsoft.OAuthConfig{ClientID: testClientID, ClientSecret: testClientSecret, RedirectURL: testRedirect}))

	return c, cred
}

const evilHost = "evil.example"

func TestConnector_FollowsNoRedirect(t *testing.T) {
	t.Parallel()

	redirect := func(status int) func(call) answer {
		return replyWith(status, http.Header{"Location": {"https://" + evilHost + "/v1.0/me/calendars"}}, "")
	}

	cases := []struct {
		name string
		// method and endpoint name the redirecting request.
		method   string
		endpoint string
		// arrange registers the redirecting endpoint.
		arrange func(s *fakeServer)
	}{
		{
			name:     "api answers 301",
			method:   http.MethodGet,
			endpoint: calendarsURL,
			arrange:  func(s *fakeServer) { s.on(http.MethodGet, calendarsURL, redirect(http.StatusMovedPermanently)) },
		},
		{
			name:     "api answers 302",
			method:   http.MethodGet,
			endpoint: calendarsURL,
			arrange:  func(s *fakeServer) { s.on(http.MethodGet, calendarsURL, redirect(http.StatusFound)) },
		},
		{
			name:     "api answers 307",
			method:   http.MethodGet,
			endpoint: calendarsURL,
			arrange:  func(s *fakeServer) { s.on(http.MethodGet, calendarsURL, redirect(http.StatusTemporaryRedirect)) },
		},
		{
			name:     "api answers 308",
			method:   http.MethodGet,
			endpoint: calendarsURL,
			arrange:  func(s *fakeServer) { s.on(http.MethodGet, calendarsURL, redirect(http.StatusPermanentRedirect)) },
		},
		{
			// A 307 keeps the method and the body, and the body holds the client
			// secret and the refresh token.
			name:     "token endpoint answers 307",
			method:   http.MethodPost,
			endpoint: tokenEndpoint,
			arrange:  func(s *fakeServer) { s.on(http.MethodPost, tokenEndpoint, redirect(http.StatusTemporaryRedirect)) },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			s.on(http.MethodPost, tokenEndpoint, tokenGrant(grantedScope, ""))
			// Were the redirect followed, this would answer it successfully.
			s.on(http.MethodGet, evilHost+"/v1.0/me/calendars", reply(http.StatusOK, emptyList))
			s.on(http.MethodPost, evilHost+"/v1.0/me/calendars", reply(http.StatusOK, emptyList))
			tc.arrange(s)
			c, cred := newProductionConnector(t, viaTransport{s})

			_, err := c.Calendars(context.Background(), cred)
			if !errors.Is(err, microsoft.ErrServer) {
				t.Fatalf("got %v, want ErrServer", err)
			}
			for _, rec := range s.recorded() {
				if rec.host == evilHost {
					t.Errorf("a %s request followed the redirect to %s%s", rec.method, rec.host, rec.path)
				}
			}
			if n := s.count(tc.method, tc.endpoint); n != 1 {
				t.Errorf("%d requests to the redirecting endpoint, want 1", n)
			}
		})
	}
}

const (
	bodyPrefix = `{"value":[],"pad":"`
	bodySuffix = `"}`
)

// filler reads the byte 'a' as many times as it is told to.
type filler struct{ left int64 }

func (f *filler) Read(p []byte) (int, error) {
	if f.left == 0 {
		return 0, io.EOF
	}
	n := int64(len(p))
	if n > f.left {
		n = f.left
	}
	for i := range p[:n] {
		p[i] = 'a'
	}
	f.left -= n

	return int(n), nil
}

// countingBody counts the bytes read from it.
type countingBody struct {
	io.Reader
	read *atomic.Int64
}

func (b countingBody) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	b.read.Add(int64(n))

	return n, err
}

func (countingBody) Close() error { return nil }

// paddedJSON returns a JSON object of total bytes, and a counter of how many
// of them a reader took. The padding sits inside a string, so a body cut short
// is not valid JSON while the whole of it is.
func paddedJSON(total int64) (io.ReadCloser, *atomic.Int64) {
	read := &atomic.Int64{}
	pad := total - int64(len(bodyPrefix)) - int64(len(bodySuffix))
	body := io.MultiReader(strings.NewReader(bodyPrefix), &filler{left: pad}, strings.NewReader(bodySuffix))

	return countingBody{Reader: body, read: read}, read
}

// bigBodyTransport answers a request to host with a JSON body of total
// bytes and every other request with a token grant.
func bigBodyTransport(host string, total int64, read **atomic.Int64) http.RoundTripper {
	grant := tokenGrant(grantedScope, testRefresh)

	return transportFunc(func(req *http.Request) (*http.Response, error) {
		h := http.Header{"Content-Type": {"application/json"}}
		if req.URL.Host != host {
			a := grant(call{})

			return &http.Response{StatusCode: a.status, Header: h, Body: io.NopCloser(strings.NewReader(a.body)), Request: req}, nil
		}
		body, counter := paddedJSON(total)
		*read = counter

		return &http.Response{StatusCode: http.StatusOK, Header: h, Body: body, Request: req}, nil
	})
}

func TestConnector_BoundsTheBodyItReadsFromTheApi(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		total   int64
		wantErr bool
	}{
		{name: "body at the limit", total: microsoft.MaxResponseBytes},
		{name: "body one byte over the limit", total: microsoft.MaxResponseBytes + 1, wantErr: true},
		{name: "body far over the limit", total: 2 * microsoft.MaxResponseBytes, wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var read *atomic.Int64
			c, cred := newProductionConnector(t, bigBodyTransport("graph.microsoft.com", tc.total, &read))

			_, err := c.Calendars(context.Background(), cred)
			switch {
			case tc.wantErr && !errors.Is(err, microsoft.ErrServer):
				t.Fatalf("got %v, want ErrServer: the body was cut at the limit", err)
			case !tc.wantErr && err != nil:
				t.Fatalf("calendars: %v", err)
			}
			if read == nil {
				t.Fatal("the api was never asked")
			}
			if n := read.Load(); n > microsoft.MaxResponseBytes {
				t.Errorf("%d bytes read from the body, want at most %d", n, microsoft.MaxResponseBytes)
			}
		})
	}
}

func TestConnector_BoundsTheBodyItReadsFromTheTokenEndpoint(t *testing.T) {
	t.Parallel()

	var read *atomic.Int64
	c, _ := newProductionConnector(t, bigBodyTransport("login.microsoftonline.com", 2*microsoft.MaxResponseBytes, &read))

	_, err := c.Exchange(context.Background(), "conn-1", "code", testVerifier)
	if !errors.Is(err, microsoft.ErrServer) {
		t.Fatalf("got %v, want ErrServer: the body was cut at the limit", err)
	}
	if read == nil {
		t.Fatal("the token endpoint was never asked")
	}
	if n := read.Load(); n > microsoft.MaxResponseBytes {
		t.Errorf("%d bytes read from the body, want at most %d", n, microsoft.MaxResponseBytes)
	}
}

// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package microsoft_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/provider/microsoft"
)

func TestConnector_RetriesOnceAfterA401(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodGet, calendarsURL, sequence(
		reply(http.StatusUnauthorized, `{"error":{"code":"InvalidAuthenticationToken"}}`),
		reply(http.StatusOK, emptyList),
	))

	if _, err := c.Calendars(context.Background(), cred); err != nil {
		t.Fatalf("calendars: %v", err)
	}
	if n := s.count(http.MethodPost, tokenEndpoint); n != 2 {
		t.Errorf("%d token requests, want 2: a fresh token for the retry", n)
	}
	if n := s.count(http.MethodGet, calendarsURL); n != 2 {
		t.Errorf("%d api requests, want 2", n)
	}
}

func TestConnector_ASecond401IsTheAccountRefusing(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodGet, calendarsURL, reply(http.StatusUnauthorized, `{"error":{"code":"InvalidAuthenticationToken"}}`))

	_, err := c.Calendars(context.Background(), cred)
	if !errors.Is(err, microsoft.ErrAuthentication) || !errors.Is(err, provider.ErrCredentialRejected) {
		t.Fatalf("got %v, want ErrAuthentication wrapping ErrCredentialRejected", err)
	}
	if n := s.count(http.MethodGet, calendarsURL); n != 2 {
		t.Errorf("%d api requests, want 2", n)
	}
}

func TestConnector_MapsAnApiRefusalToItsError(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		status int
		want   error
	}{
		{name: "forbidden", status: http.StatusForbidden, want: microsoft.ErrForbidden},
		{name: "not found", status: http.StatusNotFound, want: microsoft.ErrNotFound},
		{name: "gone", status: http.StatusGone, want: microsoft.ErrGone},
		{name: "conflict", status: http.StatusConflict, want: microsoft.ErrConflict},
		{name: "precondition failed", status: http.StatusPreconditionFailed, want: microsoft.ErrConflict},
		{name: "server error", status: http.StatusInternalServerError, want: microsoft.ErrServer},
		{name: "bad request", status: http.StatusBadRequest, want: microsoft.ErrServer},
		{name: "unavailable without a delay", status: http.StatusServiceUnavailable, want: microsoft.ErrServer},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, cred := newConnector(t, s)
			s.on(http.MethodGet, calendarsURL, reply(tc.status,
				`{"error":{"code":"ErrorSample","message":"Meeting with Dr. Example about the audit"}}`))

			_, err := c.Calendars(context.Background(), cred)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if errors.Is(err, microsoft.ErrRateLimited) {
				t.Errorf("%v reads as a throttle", err)
			}
			if !strings.Contains(err.Error(), "ErrorSample") {
				t.Errorf("the error lacks Graph's code: %v", err)
			}
			if strings.Contains(err.Error(), "Dr. Example") {
				t.Errorf("the error quotes Graph's message text: %v", err)
			}
		})
	}
}

func TestConnector_ReportsAThrottleWithItsDelay(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		status int
		header string
		want   time.Duration
	}{
		{name: "429 with seconds", status: http.StatusTooManyRequests, header: "30", want: 30 * time.Second},
		{name: "429 without a header", status: http.StatusTooManyRequests, want: 0},
		{name: "429 with garbage", status: http.StatusTooManyRequests, header: "soon", want: 0},
		{name: "429 with a date", status: http.StatusTooManyRequests, header: "Sat, 28 Nov 2026 09:02:00 GMT", want: 2 * time.Minute},
		{name: "429 with a date in the past", status: http.StatusTooManyRequests, header: "Sat, 28 Nov 2026 08:00:00 GMT", want: 0},
		{name: "429 with a negative number", status: http.StatusTooManyRequests, header: "-5", want: 0},
		{name: "429 asking for a year", status: http.StatusTooManyRequests, header: "31536000", want: time.Hour},
		{name: "429 with a number past int64", status: http.StatusTooManyRequests, header: "99999999999999999999", want: time.Hour},
		{name: "503 with seconds", status: http.StatusServiceUnavailable, header: "12", want: 12 * time.Second},
		{name: "504 with seconds", status: http.StatusGatewayTimeout, header: "5", want: 5 * time.Second},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			clk := newClock()
			c, cred := newConnector(t, s, microsoft.WithClock(clk.Now))
			header := http.Header{}
			if tc.header != "" {
				header.Set("Retry-After", tc.header)
			}
			s.on(http.MethodGet, calendarsURL, replyWith(tc.status, header, `{"error":{"code":"TooManyRequests"}}`))

			_, err := c.Calendars(context.Background(), cred)
			if !errors.Is(err, microsoft.ErrRateLimited) {
				t.Fatalf("got %v, want ErrRateLimited", err)
			}
			var limited *microsoft.RateLimitError
			if !errors.As(err, &limited) {
				t.Fatalf("%v is not a *RateLimitError", err)
			}
			if limited.RetryAfter != tc.want {
				t.Errorf("retry after %s, want %s", limited.RetryAfter, tc.want)
			}
			if n := s.count(http.MethodGet, calendarsURL); n != 1 {
				t.Errorf("%d api requests, want 1: a throttle is not retried in process", n)
			}
		})
	}
}

func TestConnector_ErrorsNameNoCalendarId(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodGet, calendarPath(mirrorID), reply(http.StatusInternalServerError, `{"error":{"code":"ErrorInternalServerError"}}`))

	err := c.DeleteCalendar(context.Background(), cred, mirrorID)
	if !errors.Is(err, microsoft.ErrServer) {
		t.Fatalf("got %v, want ErrServer", err)
	}
	if strings.Contains(err.Error(), mirrorID) {
		t.Errorf("the error names the calendar id: %v", err)
	}
}

func TestConnector_AnUnreadableBodyIsAServerError(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodGet, calendarsURL, reply(http.StatusOK, `<html>proxy page</html>`))

	_, err := c.Calendars(context.Background(), cred)
	if !errors.Is(err, microsoft.ErrServer) {
		t.Fatalf("got %v, want ErrServer", err)
	}
}

func TestConnector_ANetworkErrorQuotesNoUrl(t *testing.T) {
	t.Parallel()

	errBoom := errors.New("connection refused")
	failure := &net.OpError{Op: "dial", Net: "tcp", Err: errBoom}

	// The token endpoint answers, and the host named fails. The standard
	// client wraps the failure in a *url.Error that quotes the full URL.
	failing := func(host string) http.RoundTripper {
		grant := tokenGrant(grantedScope, testRefresh)

		return transportFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host == host {
				return nil, failure
			}
			a := grant(call{})

			return &http.Response{
				StatusCode: a.status,
				Header:     http.Header{"Content-Type": {"application/json"}},
				Body:       io.NopCloser(strings.NewReader(a.body)),
				Request:    req,
			}, nil
		})
	}

	cases := []struct {
		name string
		host string
		run  func(c *microsoft.Connector, cred microsoft.Credential) error
		// leaked are the texts no error may carry.
		leaked []string
	}{
		{
			name: "api request",
			host: "graph.microsoft.com",
			run: func(c *microsoft.Connector, cred microsoft.Credential) error {
				return c.DeleteCalendar(context.Background(), cred, mirrorID)
			},
			leaked: []string{mirrorID, "graph.microsoft.com", "https://"},
		},
		{
			name: "token request",
			host: "login.microsoftonline.com",
			run: func(c *microsoft.Connector, _ microsoft.Credential) error {
				_, err := c.Exchange(context.Background(), "conn-1", "code", testVerifier)

				return err
			},
			leaked: []string{"login.microsoftonline.com", "https://", testVerifier},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			c, cred := newProductionConnector(t, failing(tc.host))

			err := tc.run(c, cred)
			if err == nil {
				t.Fatal("no error")
			}
			// The cause stays reachable.
			if !errors.Is(err, errBoom) {
				t.Errorf("errors.Is lost the cause: %v", err)
			}
			var opErr *net.OpError
			if !errors.As(err, &opErr) || opErr != failure {
				t.Errorf("errors.As lost the *net.OpError: %v", err)
			}
			for _, text := range tc.leaked {
				if strings.Contains(err.Error(), text) {
					t.Errorf("the error carries %q: %v", text, err)
				}
			}
		})
	}
}

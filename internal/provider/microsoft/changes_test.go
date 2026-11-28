// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package microsoft_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/provider/microsoft"
)

const deltaURL = apiHost + "/me/calendars/" + primaryID + "/calendarView/delta"

// deltaRoute answers the recorded delta pages by the token in the query.
func deltaRoute(t *testing.T) func(call) answer {
	t.Helper()

	first, second := fixture(t, "delta_initial_1.json"), fixture(t, "delta_initial_2.json")
	incremental := fixture(t, "delta_incremental.json")

	return func(c call) answer {
		switch {
		case c.query.Get("$skiptoken") != "":
			return second(c)
		case c.query.Get("$deltatoken") == "GwcmAwdd1a":
			return incremental(c)
		default:
			return first(c)
		}
	}
}

const eventPrefix = eventsURL + "/"

// bare answers the single event read of an event that has no marker.
func bare(id string) func(call) answer {
	return reply(http.StatusOK, `{"id":"`+id+`"}`)
}

func newDeltaConnector(t *testing.T, s *fakeServer) (*microsoft.Connector, microsoft.Credential, *clock) {
	t.Helper()

	// A delta page carries no extended properties, so each upserted event is
	// read once more for its marker.
	s.on(http.MethodGet, eventPrefix+"AAMkAGI2THVSAAA=", bare("AAMkAGI2THVSAAA="))
	s.on(http.MethodGet, eventPrefix+"AAMkAGI2THVSAAB=", fixture(t, "event_marker.json"))
	s.on(http.MethodGet, eventPrefix+"AAMkAGI2THVSAAD=", bare("AAMkAGI2THVSAAD="))
	s.on(http.MethodGet, eventPrefix+"a", bare("a"))

	clk := newClock()
	c, cred := newConnector(t, s, microsoft.WithClock(clk.Now))

	return c, cred, clk
}

func TestConnector_Changes_initialSyncThenIncremental(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred, _ := newDeltaConnector(t, s)
	s.on(http.MethodGet, deltaURL, deltaRoute(t))
	ctx := context.Background()

	first, err := c.Changes(ctx, cred, primaryID, provider.SyncToken{})
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	if first.State != provider.PageStateContinued {
		t.Fatalf("first page state = %s, want continued", first.State)
	}
	if len(first.Changes) != 1 || first.Changes[0].Kind != provider.ChangeKindUpsert {
		t.Fatalf("first page changes = %+v, want one upsert and no deletion", first.Changes)
	}
	if err := first.Validate(); err != nil {
		t.Errorf("first page does not validate: %v", err)
	}

	req := s.last(t, http.MethodGet, deltaURL)
	if got := req.query.Get("startDateTime"); got != "2026-10-29T09:00:00Z" {
		t.Errorf("startDateTime = %q, want 30 days before the clock", got)
	}
	if got := req.query.Get("endDateTime"); got != "2027-11-28T09:00:00Z" {
		t.Errorf("endDateTime = %q, want 365 days after the clock", got)
	}
	for _, key := range []string{"$expand", "$filter", "$select", "$orderby", "$search"} {
		if req.query.Has(key) {
			t.Errorf("the delta call carries %s, which a calendar view's delta does not support", key)
		}
	}
	prefer := req.header.Get("Prefer")
	for _, part := range []string{`outlook.timezone="UTC"`, `outlook.body-content-type="text"`, "odata.maxpagesize=100"} {
		if !strings.Contains(prefer, part) {
			t.Errorf("Prefer = %q, missing %s", prefer, part)
		}
	}

	second, err := c.Changes(ctx, cred, primaryID, first.Token)
	if err != nil {
		t.Fatalf("second page: %v", err)
	}
	if second.State != provider.PageStateComplete {
		t.Fatalf("second page state = %s, want complete", second.State)
	}
	if len(second.Changes) != 1 || second.Changes[0].EventID != provider.EventIDOf("AAMkAGI2THVSAAB=") {
		t.Fatalf("second page changes = %+v, want the all-day event only: a cancelled event is no deletion in an initial sync", second.Changes)
	}
	if got := second.Changes[0].Event.Marker; got != (provider.Marker{Edge: "edge-1", Source: "source-1"}) {
		t.Errorf("marker = %+v, want the one stored on the event", got)
	}
	read := s.last(t, http.MethodGet, eventPrefix+"AAMkAGI2THVSAAB=")
	if got := read.query.Get("$expand"); !strings.Contains(got, "calbridge_edge") || !strings.Contains(got, "calbridge_source") {
		t.Errorf("single event read $expand = %q, want both marker properties", got)
	}
	if !strings.Contains(read.header.Get("Prefer"), `outlook.timezone="UTC"`) {
		t.Errorf("single event read Prefer = %q, want UTC times", read.header.Get("Prefer"))
	}
	if got := s.count(http.MethodGet, eventPrefix+"AAMkAGI2THVSAAE="); got != 0 {
		t.Errorf("%d reads of an occurrence, want none", got)
	}
	if got := s.last(t, http.MethodGet, deltaURL).query.Get("$skiptoken"); got != "R0usmcCM996atia" {
		t.Errorf("second call skiptoken = %q, want the one from the nextLink", got)
	}
	if !second.State.Storable() {
		t.Error("a complete page is not storable")
	}

	incremental, err := c.Changes(ctx, cred, primaryID, second.Token)
	if err != nil {
		t.Fatalf("incremental: %v", err)
	}
	if incremental.State != provider.PageStateComplete {
		t.Fatalf("incremental state = %s, want complete", incremental.State)
	}

	want := []struct {
		kind provider.ChangeKind
		id   string
	}{
		{provider.ChangeKindDelete, provider.EventIDOf("AAMkAGI2THVSAAA=")},
		{provider.ChangeKindDelete, provider.EventIDOf("AAMkAGI2THVSAAC=")},
		{provider.ChangeKindDelete, provider.EventIDOf("AAMkAGI2THVSAAE=")},
		{provider.ChangeKindDelete, provider.EventIDOf("AAMkAGI2THVSAAF=")},
		{provider.ChangeKindUpsert, provider.EventIDOf("AAMkAGI2THVSAAD=")},
	}
	if len(incremental.Changes) != len(want) {
		t.Fatalf("incremental changes = %+v, want %d", incremental.Changes, len(want))
	}
	for i, w := range want {
		if got := incremental.Changes[i]; got.Kind != w.kind || got.EventID != w.id {
			t.Errorf("change %d = %s %q, want %s %q", i, got.Kind, got.EventID, w.kind, w.id)
		}
	}
	if err := incremental.Validate(); err != nil {
		t.Errorf("incremental page does not validate: %v", err)
	}
	if got := s.last(t, http.MethodGet, deltaURL).query.Get("$deltatoken"); got != "GwcmAwdd1a" {
		t.Errorf("incremental deltatoken = %q, want the one from the deltaLink", got)
	}
}

func TestConnector_Changes_markerRead(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		fn          func(call) answer
		wantChanges int
		wantErr     error
	}{
		{name: "event gone since the page", fn: reply(http.StatusNotFound, `{"error":{"code":"ErrorItemNotFound"}}`), wantChanges: 0},
		{name: "server error fails the page", fn: reply(http.StatusInternalServerError, `{}`), wantErr: microsoft.ErrServer},
		{name: "event without a marker", fn: bare("AAMkAGI2THVSAAA="), wantChanges: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, cred, _ := newDeltaConnector(t, s)
			s.on(http.MethodGet, deltaURL, deltaRoute(t))
			s.on(http.MethodGet, eventPrefix+"AAMkAGI2THVSAAA=", tt.fn)

			page, err := c.Changes(context.Background(), cred, primaryID, provider.SyncToken{})
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("error = %v, want %v", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("changes: %v", err)
			}
			if len(page.Changes) != tt.wantChanges {
				t.Fatalf("changes = %+v, want %d", page.Changes, tt.wantChanges)
			}
			for _, change := range page.Changes {
				if !change.Event.Marker.IsZero() {
					t.Errorf("marker = %+v, want none", change.Event.Marker)
				}
			}
		})
	}
}

func TestConnector_Changes_syncTokenInvalid(t *testing.T) {
	t.Parallel()

	foreign := func(link string) provider.SyncToken {
		raw, err := json.Marshal(map[string]any{"l": link, "e": time.Now().Add(400 * 24 * time.Hour).Unix()})
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}

		return provider.SyncToken{Value: base64.RawURLEncoding.EncodeToString(raw)}
	}

	tests := []struct {
		name  string
		token provider.SyncToken
	}{
		{name: "not base64", token: provider.SyncToken{Value: "!!not a token!!"}},
		{name: "not json", token: provider.SyncToken{Value: base64.RawURLEncoding.EncodeToString([]byte("plain"))}},
		{name: "no link", token: provider.SyncToken{Value: base64.RawURLEncoding.EncodeToString([]byte(`{"e":1}`))}},
		{name: "foreign host", token: foreign("https://evil.example/v1.0/me/calendars/x/calendarView/delta?$deltatoken=a")},
		{name: "plain http", token: foreign("http://graph.microsoft.com/v1.0/me/calendars/x/calendarView/delta?$deltatoken=a")},
		{name: "dot segment", token: foreign("https://graph.microsoft.com/v1.0/me/../calendars?$deltatoken=a")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, cred, _ := newDeltaConnector(t, s)

			_, err := c.Changes(context.Background(), cred, primaryID, tt.token)
			if !errors.Is(err, provider.ErrSyncTokenInvalid) {
				t.Fatalf("error = %v, want ErrSyncTokenInvalid", err)
			}
			if n := len(s.recorded()); n != 0 {
				t.Errorf("%d requests were made for a token the connector did not issue", n)
			}
		})
	}
}

func TestConnector_Changes_windowNearlyEnded(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred, clk := newDeltaConnector(t, s)
	s.on(http.MethodGet, deltaURL, deltaRoute(t))
	ctx := context.Background()

	first, err := c.Changes(ctx, cred, primaryID, provider.SyncToken{})
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	second, err := c.Changes(ctx, cred, primaryID, first.Token)
	if err != nil {
		t.Fatalf("second page: %v", err)
	}

	// A run that is still in progress keeps going past the refresh margin.
	clk.advance(200 * 24 * time.Hour)
	if _, err := c.Changes(ctx, cred, primaryID, first.Token); err != nil {
		t.Errorf("continuation after the margin: %v", err)
	}

	before := len(s.recorded())
	_, err = c.Changes(ctx, cred, primaryID, second.Token)
	if !errors.Is(err, provider.ErrSyncTokenInvalid) {
		t.Fatalf("error = %v, want ErrSyncTokenInvalid", err)
	}
	for _, r := range s.recorded()[before:] {
		if strings.Contains(r.path, "calendarView") {
			t.Errorf("a delta request was made with a position whose window is nearly over")
		}
	}
}

func TestConnector_Changes_errors(t *testing.T) {
	t.Parallel()

	gone := `{"error":{"code":"SyncStateNotFound","message":"x"}}`
	missing := `{"error":{"code":"ErrorItemNotFound","message":"x"}}`

	tests := []struct {
		name       string
		resume     bool
		fn         func(call) answer
		wantErr    error
		wantNotErr error
		wantRetry  time.Duration
	}{
		{name: "delta link expired", resume: true, fn: reply(http.StatusGone, gone), wantErr: provider.ErrSyncTokenInvalid},
		{name: "gone on an initial sync is no invalid token", fn: reply(http.StatusGone, gone), wantErr: microsoft.ErrGone, wantNotErr: provider.ErrSyncTokenInvalid},
		{name: "calendar not found", fn: reply(http.StatusNotFound, missing), wantErr: provider.ErrUnknownCalendar},
		{name: "forbidden", fn: reply(http.StatusForbidden, `{"error":{"code":"ErrorAccessDenied"}}`), wantErr: microsoft.ErrForbidden},
		{name: "server error", fn: reply(http.StatusInternalServerError, `{}`), wantErr: microsoft.ErrServer},
		{name: "neither link", fn: reply(http.StatusOK, `{"value":[]}`), wantErr: microsoft.ErrServer},
		{name: "foreign next link", fn: reply(http.StatusOK, `{"value":[],"@odata.nextLink":"https://evil.example/v1.0/x"}`), wantErr: microsoft.ErrServer},
		{name: "foreign delta link", fn: reply(http.StatusOK, `{"value":[],"@odata.deltaLink":"https://evil.example/v1.0/x"}`), wantErr: microsoft.ErrServer},
		{name: "event without an id", fn: reply(http.StatusOK, `{"value":[{"subject":"x"}],"@odata.deltaLink":"https://graph.microsoft.com/v1.0/me/calendars/a/calendarView/delta?$deltatoken=a"}`), wantErr: microsoft.ErrServer},
		{name: "event with a time zone nobody knows", fn: reply(http.StatusOK, `{"value":[{"id":"a","start":{"dateTime":"2026-12-01T10:00:00.0000000","timeZone":"Mars Standard Time"},"end":{"dateTime":"2026-12-01T11:00:00.0000000","timeZone":"Mars Standard Time"}}],"@odata.deltaLink":"https://graph.microsoft.com/v1.0/me/calendars/a/calendarView/delta?$deltatoken=a"}`), wantErr: microsoft.ErrUnknownZone},
		{name: "throttled", fn: replyWith(http.StatusTooManyRequests, http.Header{"Retry-After": []string{"7"}}, `{}`), wantRetry: 7 * time.Second},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, cred, _ := newDeltaConnector(t, s)
			s.on(http.MethodGet, deltaURL, deltaRoute(t))

			token := provider.SyncToken{}
			if tt.resume {
				first, err := c.Changes(context.Background(), cred, primaryID, provider.SyncToken{})
				if err != nil {
					t.Fatalf("first page: %v", err)
				}
				second, err := c.Changes(context.Background(), cred, primaryID, first.Token)
				if err != nil {
					t.Fatalf("second page: %v", err)
				}
				token = second.Token
			}
			s.on(http.MethodGet, deltaURL, tt.fn)

			_, err := c.Changes(context.Background(), cred, primaryID, token)
			if tt.wantRetry > 0 {
				var limit *microsoft.RateLimitError
				if !errors.As(err, &limit) || limit.RetryAfter != tt.wantRetry {
					t.Fatalf("error = %v, want a rate limit of %s", err, tt.wantRetry)
				}

				return
			}
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
			if tt.wantNotErr != nil && errors.Is(err, tt.wantNotErr) {
				t.Fatalf("error = %v, must not be %v", err, tt.wantNotErr)
			}
		})
	}
}

func TestConnector_Changes_refusesBadInput(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred, _ := newDeltaConnector(t, s)

	if _, err := c.Changes(context.Background(), cred, "", provider.SyncToken{}); !errors.Is(err, provider.ErrUnknownCalendar) {
		t.Errorf("empty calendar id: error = %v, want ErrUnknownCalendar", err)
	}
	if _, err := c.Changes(context.Background(), nil, primaryID, provider.SyncToken{}); !errors.Is(err, provider.ErrCredentialMissing) {
		t.Errorf("nil credential: error = %v, want ErrCredentialMissing", err)
	}
	if n := len(s.recorded()); n != 0 {
		t.Errorf("%d requests were made", n)
	}
}

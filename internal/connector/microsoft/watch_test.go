// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

const (
	subscriptionAnswer = `{"id":"sub-1","expirationDateTime":"2026-12-23T08:00:00.0000000Z","resource":"x","clientState":"secret"}`
	webhookAddress     = "https://api.example.com/v1/push/microsoft"
)

var testChannel = connector.Channel{ID: "channel-1", Token: "state", Address: webhookAddress}

// wantExpiry is what a create and a renewal ask for at testNow.
var wantExpiry = testNow.Add(subscriptionLifetime).Format(expiryLayout)

func TestWatchSendsTheSubscription(t *testing.T) {
	t.Parallel()

	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1.0/subscriptions" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer access" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("headers = %v", r.Header)
		}
		doc := readBody(t, r)
		want := map[string]any{
			"changeType":               "created,updated,deleted",
			"resource":                 "/me/calendars/cal-1/events",
			"notificationUrl":          "https://api.example.com/v1/push/microsoft",
			"lifecycleNotificationUrl": "https://api.example.com/v1/push/microsoft",
			"clientState":              "state",
			"expirationDateTime":       wantExpiry,
		}
		for k, v := range want {
			if doc[k] != v {
				t.Errorf("%s = %v, want %v", k, doc[k], v)
			}
		}
		if len(doc) != len(want) {
			t.Errorf("body = %v", doc)
		}
		_, _ = w.Write([]byte(subscriptionAnswer))
	})
	res, err := f.p.Watch(context.Background(), cred(), "cal-1", testChannel)
	if err != nil {
		t.Fatal(err)
	}
	if res.ResourceID != "sub-1" || !res.Expires.Equal(time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)) {
		t.Errorf("result = %+v", res)
	}
}

func TestSubscriptionLifetimeIsWithinTheLimitOfGraph(t *testing.T) {
	t.Parallel()

	if subscriptionLifetime > 4230*time.Minute {
		t.Errorf("lifetime = %v, Graph allows 4230 minutes for events", subscriptionLifetime)
	}
}

func TestRenewPatchesTheExpiry(t *testing.T) {
	t.Parallel()

	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch || r.URL.EscapedPath() != "/v1.0/subscriptions/sub%2F1" {
			t.Errorf("request = %s %s", r.Method, r.URL.EscapedPath())
		}
		doc := readBody(t, r)
		if len(doc) != 1 || doc["expirationDateTime"] != wantExpiry {
			t.Errorf("body = %v", doc)
		}
		_, _ = w.Write([]byte(subscriptionAnswer))
	})
	res, err := f.p.RenewChannel(context.Background(), cred(), "channel-1", "sub/1")
	if err != nil || res.ResourceID != "sub-1" {
		t.Fatalf("RenewChannel = %+v, %v", res, err)
	}
}

func TestStopChannelDeletes(t *testing.T) {
	t.Parallel()

	var status atomic.Int32
	status.Store(http.StatusNoContent)
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.Path != "/v1.0/subscriptions/sub-1" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(int(status.Load()))
	})
	if err := f.p.StopChannel(context.Background(), cred(), "channel-1", "sub-1"); err != nil {
		t.Errorf("204: %v", err)
	}
	// A subscription that is gone counts as removed.
	status.Store(http.StatusNotFound)
	if err := f.p.StopChannel(context.Background(), cred(), "channel-1", "sub-1"); err != nil {
		t.Errorf("404: %v", err)
	}
	status.Store(http.StatusForbidden)
	if c := code(t, f.p.StopChannel(context.Background(), cred(), "channel-1", "sub-1")); c != connector.CodeForbidden {
		t.Errorf("403: code = %s", c)
	}
}

func TestSubscriptionCallsRetryThrottling(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	f := newFake(t, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(subscriptionAnswer))
	})
	if _, err := f.p.RenewChannel(context.Background(), cred(), "channel-1", "sub-1"); err != nil {
		t.Fatal(err)
	}
	if s := f.slept(); len(s) != 1 || s[0] != 7*time.Second {
		t.Errorf("sleeps = %v, want [7s]", s)
	}
}

func TestSubscriptionCallsGiveThrottledWhenRetriesRunOut(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	f := newFake(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "9")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	_, err := f.p.Watch(context.Background(), cred(), "c", testChannel)
	if c := code(t, err); c != connector.CodeThrottled {
		t.Fatalf("code = %s", c)
	}
	var ce *connector.Error
	if !errors.As(err, &ce) || ce.RetryAfter != 9*time.Second {
		t.Errorf("RetryAfter = %v", ce)
	}
	if n := calls.Load(); n != maxRetries+1 {
		t.Errorf("calls = %d, want %d", n, maxRetries+1)
	}
}

func TestWatchAndRenewMapErrors(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		status int
		body   string
		want   connector.Code
	}{
		{http.StatusNotFound, `{"error":{"code":"ResourceNotFound"}}`, connector.CodeNotFound},
		{http.StatusUnauthorized, ``, connector.CodeReauthorize},
		{http.StatusOK, `{"id":""}`, connector.CodeInvalidResponse},
		{http.StatusOK, `{"id":"x","expirationDateTime":"soon"}`, connector.CodeInvalidResponse},
	} {
		f := newFake(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
		})
		if _, err := f.p.RenewChannel(context.Background(), cred(), "channel-1", "sub-1"); code(t, err) != tc.want {
			t.Errorf("RenewChannel %d %s: code = %v, want %s", tc.status, tc.body, connector.CodeOf(err), tc.want)
		}
		if _, err := f.p.Watch(context.Background(), cred(), "c", testChannel); code(t, err) != tc.want {
			t.Errorf("Watch %d %s: code = %v, want %s", tc.status, tc.body, connector.CodeOf(err), tc.want)
		}
	}
}

// SPDX-License-Identifier: Elastic-2.0

package google

import (
	"net/http"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

func TestWatchSendsTheChannelAndParsesTheAnswer(t *testing.T) {
	t.Parallel()

	expires := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name       string
		expiration string
	}{
		{"expiration as a string", `"1798452000000"`},
		{"expiration as a number", `1798452000000`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.EscapedPath() != "/calendar/v3/calendars/work@example.org/events/watch" {
					t.Errorf("request = %s %s", r.Method, r.URL.EscapedPath())
				}
				if r.Header.Get("Authorization") != "Bearer access" || r.Header.Get("Content-Type") != "application/json" {
					t.Errorf("headers = %v", r.Header)
				}
				doc := readBody(t, r)
				want := map[string]any{"id": "chan-1", "type": "web_hook", "address": "https://api.example.com/v1/push/google", "token": "secret-token"}
				for k, v := range want {
					if doc[k] != v {
						t.Errorf("body[%s] = %v, want %v", k, doc[k], v)
					}
				}
				_, _ = w.Write([]byte(`{"kind":"api#channel","id":"chan-1","resourceId":"res-9","expiration":` + tt.expiration + `}`))
			})
			got, err := f.p.Watch(t.Context(), cred(), "work@example.org", connector.Channel{
				ID: "chan-1", Token: "secret-token", Address: "https://api.example.com/v1/push/google",
			})
			if err != nil {
				t.Fatal(err)
			}
			if got.ResourceID != "res-9" || !got.Expires.Equal(time.UnixMilli(1798452000000)) {
				t.Errorf("Watch = %+v", got)
			}
			if !got.Expires.Equal(expires) {
				t.Errorf("expires = %v, want %v", got.Expires, expires)
			}
		})
	}
}

func TestWatchRejectsAnIncompleteAnswer(t *testing.T) {
	t.Parallel()

	for name, answer := range map[string]string{
		"no resource ID":        `{"expiration":"1798452000000"}`,
		"empty resource ID":     `{"resourceId":"","expiration":"1798452000000"}`,
		"no expiration":         `{"resourceId":"res"}`,
		"expiration not a time": `{"resourceId":"res","expiration":"soon"}`,
		"expiration zero":       `{"resourceId":"res","expiration":"0"}`,
		"not JSON":              `nope`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFake(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(answer)) })
			_, err := f.p.Watch(t.Context(), cred(), "work@example.org", connector.Channel{ID: "c", Token: "t", Address: "https://x"})
			if got := code(t, err); got != connector.CodeInvalidResponse {
				t.Errorf("code = %q, want invalid_response", got)
			}
		})
	}
}

func TestWatchMapsStatusToCode(t *testing.T) {
	t.Parallel()

	for status, want := range map[int]connector.Code{
		http.StatusUnauthorized: connector.CodeReauthorize,
		http.StatusForbidden:    connector.CodeForbidden,
		http.StatusNotFound:     connector.CodeNotFound,
	} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()

			f := newFake(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })
			_, err := f.p.Watch(t.Context(), cred(), "work@example.org", connector.Channel{ID: "c", Token: "t", Address: "https://x"})
			if got := code(t, err); got != want {
				t.Errorf("code = %q, want %q", got, want)
			}
		})
	}
}

func TestStopChannelSendsIDAndResourceID(t *testing.T) {
	t.Parallel()

	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/calendar/v3/channels/stop" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		doc := readBody(t, r)
		if doc["id"] != "chan-1" || doc["resourceId"] != "res-9" {
			t.Errorf("body = %v", doc)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	if err := f.p.StopChannel(t.Context(), cred(), "chan-1", "res-9"); err != nil {
		t.Fatal(err)
	}
}

func TestStopChannelErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		status int
		want   connector.Code
	}{
		{"a channel that is gone counts as stopped", http.StatusNotFound, ""},
		{"the access token is rejected", http.StatusUnauthorized, connector.CodeReauthorize},
		{"Google is down", http.StatusInternalServerError, connector.CodeUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFake(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(tt.status) })
			err := f.p.StopChannel(t.Context(), cred(), "c", "r")
			if tt.want == "" {
				if err != nil {
					t.Errorf("StopChannel = %v, want nil", err)
				}
				return
			}
			if got := code(t, err); got != tt.want {
				t.Errorf("code = %q, want %q", got, tt.want)
			}
		})
	}
}

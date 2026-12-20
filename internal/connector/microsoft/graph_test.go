// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

const secretMessage = "the secret message of Graph"

func TestRetries(t *testing.T) {
	t.Parallel()

	date := testNow.Add(5 * time.Second).UTC().Format(http.TimeFormat)
	tests := []struct {
		name       string
		statuses   []int // answers in order, the last repeats
		headers    []string
		wantCalls  int
		wantSleeps []time.Duration
		wantCode   connector.Code // empty: success
		wantRetry  time.Duration
	}{
		{"429 with seconds", []int{429, 200}, []string{"2"}, 2, []time.Duration{2 * time.Second}, "", 0},
		{"429 with a date", []int{429, 200}, []string{date}, 2, []time.Duration{5 * time.Second}, "", 0},
		{"Retry-After is capped", []int{429, 200}, []string{"3600"}, 2, []time.Duration{time.Minute}, "", 0},
		{"no header: jittered backoff", []int{429, 429, 200}, nil, 3, []time.Duration{750 * time.Millisecond, 1500 * time.Millisecond}, "", 0},
		{"three retries then throttled", []int{429}, []string{"7"}, 4, []time.Duration{7 * time.Second, 7 * time.Second, 7 * time.Second}, connector.CodeThrottled, 7 * time.Second},
		{"503 is retried", []int{503, 200}, nil, 2, []time.Duration{750 * time.Millisecond}, "", 0},
		{"503 forever is unavailable", []int{503}, nil, 4, []time.Duration{750 * time.Millisecond, 1500 * time.Millisecond, 3 * time.Second}, connector.CodeUnavailable, 0},
		{"504 is retried", []int{504, 200}, []string{"1"}, 2, []time.Duration{time.Second}, "", 0},
		{"400 is not retried", []int{400}, nil, 1, nil, connector.CodeInvalidResponse, 0},
		{"500 is not retried", []int{500}, nil, 1, nil, connector.CodeUnavailable, 0},
		{"401 is reauthorize", []int{401}, nil, 1, nil, connector.CodeReauthorize, 0},
		{"403 is forbidden", []int{403}, nil, 1, nil, connector.CodeForbidden, 0},
		{"404 is not found", []int{404}, nil, 1, nil, connector.CodeNotFound, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			f := newFake(t, func(w http.ResponseWriter, _ *http.Request) {
				n := int(calls.Add(1)) - 1
				status := tt.statuses[min(n, len(tt.statuses)-1)]
				if status != 200 {
					if len(tt.headers) > 0 {
						w.Header().Set("Retry-After", tt.headers[min(n, len(tt.headers)-1)])
					}
					w.WriteHeader(status)
					_, _ = fmt.Fprintf(w, `{"error":{"code":"someCode","message":%q}}`, secretMessage)
					return
				}
				_, _ = w.Write([]byte(`{"id":"acct","mail":"a@example.org"}`))
			})
			_, err := f.p.readMe(context.Background(), cred())
			if int(calls.Load()) != tt.wantCalls {
				t.Errorf("calls = %d, want %d", calls.Load(), tt.wantCalls)
			}
			if diff := cmp.Diff(tt.wantSleeps, f.slept()); diff != "" {
				t.Errorf("sleeps (-want +got):\n%s", diff)
			}
			if tt.wantCode == "" {
				if err != nil {
					t.Fatalf("error = %v", err)
				}
				return
			}
			if got := code(t, err); got != tt.wantCode {
				t.Errorf("code = %q, want %q", got, tt.wantCode)
			}
			var ce *connector.Error
			if errors.As(err, &ce) && ce.RetryAfter != tt.wantRetry {
				t.Errorf("RetryAfter = %v, want %v", ce.RetryAfter, tt.wantRetry)
			}
			if strings.Contains(err.Error(), secretMessage) || strings.Contains(err.Error(), "someCode") {
				t.Errorf("error holds the text of Graph: %v", err)
			}
		})
	}
}

func TestContextEndsTheWait(t *testing.T) {
	t.Parallel()

	f := newFake(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(429) })
	f.p.Sleep = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := f.p.readMe(ctx, cred())
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}

func TestErrorKeepsTheURLOut(t *testing.T) {
	t.Parallel()

	f := newFake(t, nil)
	f.srv.Close()
	_, err := f.p.readMe(context.Background(), cred())
	if got := code(t, err); got != connector.CodeUnavailable {
		t.Errorf("code = %q", got)
	}
	if strings.Contains(err.Error(), "http") {
		t.Errorf("error holds a URL: %v", err)
	}
}

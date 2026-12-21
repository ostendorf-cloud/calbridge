// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
	"github.com/ostendorf-cloud/calbridge/internal/httpserver"
	"github.com/ostendorf-cloud/calbridge/internal/metrics"
	"github.com/ostendorf-cloud/calbridge/internal/push"
)

const pushPath = "/v1/push/google"

// fakeReceiver records the notifications it gets. It "accepts" the one with the token good.
type fakeReceiver struct {
	mu       sync.Mutex
	got      []push.Notification
	accepted int
}

func (f *fakeReceiver) Receive(_ context.Context, n push.Notification) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, n)
	if n.Token == "good" {
		f.accepted++
	}
}

func (f *fakeReceiver) calls() []push.Notification {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]push.Notification(nil), f.got...)
}

func pushHandler(t *testing.T, r httpserver.PushReceiver, mod func(*httpserver.Options)) http.Handler {
	t.Helper()
	opts := httpserver.Options{
		Logger:         slog.New(slog.DiscardHandler),
		AllowedOrigins: []string{"https://app.example.com"},
		AllowedHosts:   []string{"api.example.com"},
	}
	// A nil *fakeReceiver in the interface would mean push is on.
	if r != nil {
		opts.Push = r
	}
	if mod != nil {
		mod(&opts)
	}
	h, err := httpserver.New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return h
}

func notify(h http.Handler, header map[string]string, body io.Reader) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, pushPath, body)
	req.Host = "api.example.com"
	req.RemoteAddr = "203.0.113.9:4711"
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestPushAnswersEveryNotificationTheSame(t *testing.T) {
	t.Parallel()

	rcv := &fakeReceiver{}
	h := pushHandler(t, rcv, nil)
	headers := func(token, channel, resource string) map[string]string {
		return map[string]string{
			"X-Goog-Channel-ID": channel, "X-Goog-Channel-Token": token, "X-Goog-Resource-ID": resource,
			"X-Goog-Resource-State": "exists",
		}
	}
	tests := []struct {
		name   string
		header map[string]string
	}{
		{"accepted", headers("good", "6f1b6c0e-6a4a-4d4f-9f64-0c63b2f66f00", "res")},
		{"unknown channel", headers("other", "00000000-0000-0000-0000-000000000001", "res")},
		{"forged token", headers("forged", "6f1b6c0e-6a4a-4d4f-9f64-0c63b2f66f00", "res")},
		{"malformed channel", headers("good", "not a uuid", "res")},
		{"no headers but the state", map[string]string{"X-Goog-Resource-State": "exists"}},
		{"not_exists", func() map[string]string {
			m := headers("good", "6f1b6c0e-6a4a-4d4f-9f64-0c63b2f66f00", "res")
			m["X-Goog-Resource-State"] = "not_exists"
			return m
		}()},
		{"sync", func() map[string]string {
			m := headers("good", "6f1b6c0e-6a4a-4d4f-9f64-0c63b2f66f00", "res")
			m["X-Goog-Resource-State"] = "sync"
			return m
		}()},
		{"an unknown state", func() map[string]string {
			m := headers("good", "6f1b6c0e-6a4a-4d4f-9f64-0c63b2f66f00", "res")
			m["X-Goog-Resource-State"] = "deleted"
			return m
		}()},
	}
	var first *httptest.ResponseRecorder
	for _, tt := range tests {
		rec := notify(h, tt.header, nil)
		if rec.Code != http.StatusNoContent {
			t.Errorf("%s: status = %d, want 204", tt.name, rec.Code)
		}
		if rec.Body.Len() != 0 {
			t.Errorf("%s: body = %q, want empty", tt.name, rec.Body.String())
		}
		if first == nil {
			first = rec
			continue
		}
		a, b := first.Header().Clone(), rec.Header().Clone()
		a.Del("X-Request-Id")
		b.Del("X-Request-Id")
		if len(a) != len(b) {
			t.Errorf("%s: headers = %v, want %v", tt.name, b, a)
		}
		for k := range a {
			if strings.Join(a[k], ",") != strings.Join(b[k], ",") {
				t.Errorf("%s: header %s = %v, want %v", tt.name, k, b[k], a[k])
			}
		}
	}
	// Only a change reaches the receiver. A sync and an unknown state do not.
	if got := len(rcv.calls()); got != 6 {
		t.Errorf("receiver calls = %d, want 6", got)
	}
	for _, n := range rcv.calls() {
		if n.State == "sync" {
			t.Error("a sync notification reached the receiver")
		}
	}
}

func TestPushPassesTheHeadersOn(t *testing.T) {
	t.Parallel()

	rcv := &fakeReceiver{}
	h := pushHandler(t, rcv, nil)
	notify(h, map[string]string{
		"X-Goog-Channel-ID": "chan", "X-Goog-Channel-Token": "tok", "X-Goog-Resource-ID": "res", "X-Goog-Resource-State": "exists",
	}, nil)
	got := rcv.calls()
	want := push.Notification{ChannelID: "chan", Token: "tok", ResourceID: "res", State: "exists"}
	if len(got) != 1 || got[0] != want {
		t.Errorf("notifications = %+v, want %+v", got, want)
	}
}

func TestPushBodyLimit(t *testing.T) {
	t.Parallel()

	rcv := &fakeReceiver{}
	h := pushHandler(t, rcv, nil)
	header := map[string]string{"X-Goog-Resource-State": "exists"}

	for name, body := range map[string]io.Reader{
		"empty":        nil,
		"4 KiB":        bytes.NewReader(make([]byte, 4096)),
		"4 KiB hidden": io.MultiReader(bytes.NewReader(make([]byte, 4096))), // unknown length
	} {
		if rec := notify(h, header, body); rec.Code != http.StatusNoContent {
			t.Errorf("%s: status = %d, want 204", name, rec.Code)
		}
	}
	before := len(rcv.calls())
	for name, body := range map[string]io.Reader{
		"4 KiB and one":        bytes.NewReader(make([]byte, 4097)),
		"unknown length large": io.MultiReader(bytes.NewReader(make([]byte, 10_000))),
	} {
		rec := notify(h, header, body)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("%s: status = %d, want 413", name, rec.Code)
		}
		if p := readProblem(t, rec); p.Code != "payload_too_large" {
			t.Errorf("%s: code = %q", name, p.Code)
		}
	}
	if got := len(rcv.calls()); got != before {
		t.Errorf("an oversized body reached the receiver: %d calls, want %d", got, before)
	}
}

func TestPushRateLimit(t *testing.T) {
	t.Parallel()

	reg := prometheus.NewRegistry()
	pm, err := metrics.RegisterPush(reg)
	if err != nil {
		t.Fatal(err)
	}
	rcv := &fakeReceiver{}
	h := pushHandler(t, rcv, func(o *httpserver.Options) {
		o.PushRateLimit = 3
		o.PushMetrics = pm
	})
	header := map[string]string{"X-Goog-Resource-State": "exists"}
	for i := range 3 {
		if rec := notify(h, header, nil); rec.Code != http.StatusNoContent {
			t.Fatalf("request %d: status = %d, want 204", i+1, rec.Code)
		}
	}
	rec := notify(h, header, nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status over the limit = %d, want 429", rec.Code)
	}
	if p := readProblem(t, rec); p.Code != "rate_limited" {
		t.Errorf("code = %q", p.Code)
	}
	if got := len(rcv.calls()); got != 3 {
		t.Errorf("receiver calls = %d, want 3", got)
	}
	if got := notificationCount(t, reg, metrics.PushRateLimited); got != 1 {
		t.Errorf("rate_limited = %v, want 1", got)
	}
	// Another address has its own count.
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, pushPath, nil)
	req.Host = "api.example.com"
	req.RemoteAddr = "203.0.113.10:1"
	other := httptest.NewRecorder()
	h.ServeHTTP(other, req)
	if other.Code != http.StatusNoContent {
		t.Errorf("another address: status = %d, want 204", other.Code)
	}
}

// notificationCount returns the value of calbridge_push_notifications_total for the result.
func notificationCount(t *testing.T, reg *prometheus.Registry, result string) float64 {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range families {
		if f.GetName() != "calbridge_push_notifications_total" {
			continue
		}
		for _, m := range f.GetMetric() {
			if m.GetLabel()[0].GetValue() == result {
				return m.GetCounter().GetValue()
			}
		}
	}
	t.Fatalf("no series for %q", result)
	return 0
}

func TestPushNeedsNoOriginButOtherPostsDo(t *testing.T) {
	t.Parallel()

	h := pushHandler(t, &fakeReceiver{}, nil)
	if rec := notify(h, nil, nil); rec.Code != http.StatusNoContent {
		t.Errorf("push without Origin: status = %d, want 204", rec.Code)
	}
	for _, path := range []string{"/v1/auth/logout", "/v1/push/microsoft"} {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, path, nil)
		req.Host = "api.example.com"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("POST %s without Origin: status = %d, want 403", path, rec.Code)
		}
	}
}

func TestPushOffAnswersNotFound(t *testing.T) {
	t.Parallel()

	h := pushHandler(t, nil, nil)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, pushPath, nil)
	req.Host = "api.example.com"
	req.Header.Set("Origin", "https://app.example.com")
	req.Header.Set("X-Goog-Resource-State", "exists")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	off := readProblem(t, rec)

	// An unknown path answers the same.
	req = httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/v1/push/nothing", nil)
	req.Host = "api.example.com"
	req.Header.Set("Origin", "https://app.example.com")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if unknown := readProblem(t, rec); unknown != off {
		t.Errorf("push off = %+v, unknown path = %+v", off, unknown)
	}

	// A large body gets the 404 of an unknown path, too, and so does a request over the rate limit.
	big := notify(h, map[string]string{"Origin": "https://app.example.com"}, bytes.NewReader(make([]byte, 10_000)))
	if big.Code != http.StatusNotFound {
		t.Errorf("push off with a large body: status = %d, want 404", big.Code)
	}

	// Without an Origin it is as unknown as any other path, too.
	if rec := notify(h, nil, nil); rec.Code != http.StatusForbidden {
		t.Errorf("push off without Origin: status = %d, want 403", rec.Code)
	}
}

func TestPushLogsNoToken(t *testing.T) {
	t.Parallel()

	const token = "SECRET-CHANNEL-TOKEN-0123456789"
	pool, err := pgxpool.New(t.Context(), dbtest.APIURL(dbtest.NewMigrated(t)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	var logs lockedBuffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	pm, err := metrics.RegisterPush(prometheus.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	rcv := &push.Receiver{
		Channels: &push.Channels{Pool: pool},
		Trigger:  push.NewTrigger(nil, push.QueueSize, pm, logger),
		Metrics:  pm, Logger: logger,
	}
	h := pushHandler(t, rcv, func(o *httpserver.Options) { o.Logger = logger })
	rec := notify(h, map[string]string{
		"X-Goog-Channel-ID": "6f1b6c0e-6a4a-4d4f-9f64-0c63b2f66f00", "X-Goog-Channel-Token": token,
		"X-Goog-Resource-ID": "res", "X-Goog-Resource-State": "exists",
	}, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
	out := logs.String()
	if !strings.Contains(out, "push notification ignored") {
		t.Errorf("the ignored notification is not logged at debug level:\n%s", out)
	}
	if strings.Contains(out, token) {
		t.Errorf("the token shows in the log:\n%s", out)
	}
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

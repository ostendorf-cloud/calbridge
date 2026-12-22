// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/calbridge/internal/httpserver"
	"github.com/ostendorf-cloud/calbridge/internal/push"
)

const msPath = "/v1/push/microsoft"

type fakeMicrosoftReceiver struct{ calls [][]push.Notification }

func (f *fakeMicrosoftReceiver) ReceiveMicrosoft(_ context.Context, ns []push.Notification) {
	f.calls = append(f.calls, ns)
}

func microsoftHandler(t *testing.T, r httpserver.MicrosoftPushReceiver, logs io.Writer) http.Handler {
	t.Helper()
	opts := httpserver.Options{
		Logger:         slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		AllowedOrigins: []string{"https://app.example.com"},
		AllowedHosts:   []string{"api.example.com"},
	}
	// A nil *fakeMicrosoftReceiver in the interface would mean push is on.
	if r != nil {
		opts.MicrosoftPush = r
	}
	h, err := httpserver.New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return h
}

// deliver posts as Microsoft does: no Origin and no cookie.
func deliver(h http.Handler, target string, body io.Reader) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, target, body)
	req.Host = "api.example.com"
	req.RemoteAddr = "203.0.113.9:4711"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestMicrosoftValidationTokenIsEchoedAsPlainText(t *testing.T) {
	r := &fakeMicrosoftReceiver{}
	logs := &bytes.Buffer{}
	h := microsoftHandler(t, r, logs)
	token := `Validation: Testing client <script>alert(1)</script> & more+`

	rec := deliver(h, msPath+"?validationToken="+url.QueryEscape(token), nil)
	if rec.Code != http.StatusOK || rec.Body.String() != token {
		t.Errorf("answer = %d %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "text/plain" {
		t.Errorf("Content-Type = %q", got)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("headers = %v", rec.Header())
	}
	if len(r.calls) != 0 || strings.Contains(logs.String(), "alert(1)") {
		t.Errorf("calls %d, logs %s", len(r.calls), logs)
	}
	if rec := deliver(h, msPath+"?validationToken="+strings.Repeat("a", 1025), nil); rec.Code != http.StatusBadRequest {
		t.Errorf("long token: status = %d", rec.Code)
	}
}

func TestMicrosoftPushPassesThreeFieldsOn(t *testing.T) {
	r := &fakeMicrosoftReceiver{}
	logs := &bytes.Buffer{}
	h := microsoftHandler(t, r, logs)

	rec := deliver(h, msPath, strings.NewReader(`{"value":[{"subscriptionId":"sub-1","clientState":"the-state","lifecycleEvent":"missed","resourceData":{"id":"the-event"}},{"subscriptionId":"sub-2"}]}`))
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Errorf("answer = %d %q", rec.Code, rec.Body.String())
	}
	want := []push.Notification{{ResourceID: "sub-1", Token: "the-state", State: "missed"}, {ResourceID: "sub-2"}}
	if len(r.calls) != 1 || len(r.calls[0]) != 2 || r.calls[0][0] != want[0] || r.calls[0][1] != want[1] {
		t.Errorf("calls = %+v", r.calls)
	}
	for _, secret := range []string{"the-state", "the-event"} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("%s shows in the log: %s", secret, logs)
		}
	}
}

func TestMicrosoftPushAnswersAnUnreadableBodyLikeAnyOther(t *testing.T) {
	r := &fakeMicrosoftReceiver{}
	h := microsoftHandler(t, r, io.Discard)
	// Without a length, as a chunked body comes.
	large := struct{ io.Reader }{strings.NewReader(`{"value":[{"subscriptionId":"` + strings.Repeat("a", httpserver.MaxBodyBytes) + `"}]}`)}
	for name, body := range map[string]io.Reader{
		"not JSON": strings.NewReader("{"), "empty": strings.NewReader(""), "another shape": strings.NewReader(`[1]`),
		"no notification": strings.NewReader(`{}`), "too large without a length": large,
	} {
		if rec := deliver(h, msPath, body); rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
			t.Errorf("%s: answer = %d %q", name, rec.Code, rec.Body.String())
		}
	}
	if len(r.calls) != 0 {
		t.Errorf("calls = %d", len(r.calls))
	}
	if rec := deliver(h, msPath, strings.NewReader(strings.Repeat("a", httpserver.MaxBodyBytes+1))); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("too large with a length: status = %d", rec.Code)
	}
}

func TestMicrosoftPushIsRateLimited(t *testing.T) {
	h := microsoftHandler(t, &fakeMicrosoftReceiver{}, io.Discard)
	for range httpserver.DefaultPushRateLimit {
		deliver(h, msPath, strings.NewReader(`{}`))
	}
	if rec := deliver(h, msPath, strings.NewReader(`{}`)); rec.Code != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429", rec.Code)
	}
}

func TestMicrosoftPushOffIsAsUnknownAsAnyPath(t *testing.T) {
	h := microsoftHandler(t, nil, io.Discard)
	// The Origin check still applies, as for every other path.
	if rec := deliver(h, msPath+"?validationToken=abc", nil); rec.Code != http.StatusForbidden {
		t.Errorf("without Origin: status = %d", rec.Code)
	}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, msPath+"?validationToken=abc", nil)
	req.Host = "api.example.com"
	req.Header.Set("Origin", "https://app.example.com")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("with Origin: status = %d", rec.Code)
	}
}

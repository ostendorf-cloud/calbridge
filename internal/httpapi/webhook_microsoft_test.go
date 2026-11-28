// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package httpapi_test

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/ostendorf-cloud/govue/logging"

	"github.com/ostendorf-cloud/calbridge/internal/httpapi"
	"github.com/ostendorf-cloud/calbridge/internal/provider/microsoft"
)

// graphNotifier records what the route passed on. A subscription id with an
// entry in errs answers that error.
type graphNotifier struct {
	mu   sync.Mutex
	got  [][2]string
	errs map[string]error
}

func (f *graphNotifier) Notify(subscriptionID, clientState string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.got = append(f.got, [2]string{subscriptionID, clientState})

	return f.errs[subscriptionID]
}

func (f *graphNotifier) calls() [][2]string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([][2]string(nil), f.got...)
}

// graphDeps is testDeps with the Graph route mounted over notifier.
func graphDeps(t *testing.T, notifier httpapi.MicrosoftNotifier) httpapi.Deps {
	t.Helper()

	deps := testDeps(t)
	deps.MicrosoftPush = notifier
	deps.MicrosoftWebhookLimits = generousWebhookLimits()

	return deps
}

// batchOf renders a notification body the way Graph sends it.
func batchOf(pairs ...[2]string) string {
	items := make([]string, 0, len(pairs))
	for _, p := range pairs {
		items = append(items, fmt.Sprintf(
			`{"subscriptionId":%q,"clientState":%q,"changeType":"updated","resource":"Users/u/Events/e","tenantId":"t"}`, p[0], p[1]))
	}

	return `{"value":[` + strings.Join(items, ",") + `]}`
}

// postGraph sends one request the way Graph does: no cookie, no CSRF token.
func postGraph(t *testing.T, base, query, body string) *http.Response {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+httpapi.MicrosoftWebhookPath+query, strings.NewReader(body))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	t.Cleanup(func() {
		_ = resp.Body.Close()
	})

	return resp
}

func TestMicrosoftWebhook_echoesTheValidationToken(t *testing.T) {
	t.Parallel()

	// The token is sent URL encoded and must come back decoded.
	const token = "Validation: Request-Id=1a2b; ä&=?"

	notifier := &graphNotifier{}
	_, base := testClient(t, build(t, graphDeps(t, notifier)))

	resp := postGraph(t, base, "?validationToken="+url.QueryEscape(token), "")
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}

	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", resp.StatusCode)
	}
	if string(got) != token {
		t.Errorf("body = %q, want the decoded token %q", got, token)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("content type = %q, want text/plain", ct)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Error("the echo is not marked nosniff")
	}
	if n := len(notifier.calls()); n != 0 {
		t.Errorf("the handshake reached the notifier %d times", n)
	}
}

func TestMicrosoftWebhook_refusesAnOverlongValidationToken(t *testing.T) {
	t.Parallel()

	_, base := testClient(t, build(t, graphDeps(t, &graphNotifier{})))

	resp := postGraph(t, base, "?validationToken="+strings.Repeat("a", 3000), "")
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", resp.StatusCode)
	}
}

func TestMicrosoftWebhook_answersByOutcome(t *testing.T) {
	t.Parallel()

	known := [2]string{"sub-1", "state-1"}
	other := [2]string{"sub-2", "state-2"}

	cases := []struct {
		name string
		errs map[string]error
		body string
		want int
		sent int
	}{
		{name: "an accepted notification", body: batchOf(known), want: http.StatusAccepted, sent: 1},
		{name: "a batch of two", body: batchOf(known, other), want: http.StatusAccepted, sent: 2},
		{name: "an empty batch", body: `{"value":[]}`, want: http.StatusAccepted},
		{
			name: "an unknown subscription is accepted like a known one",
			errs: map[string]error{"sub-1": microsoft.ErrUnknownSubscription},
			body: batchOf(known), want: http.StatusAccepted, sent: 1,
		},
		{
			name: "a wrong client state",
			errs: map[string]error{"sub-1": microsoft.ErrBadClientState},
			body: batchOf(known), want: http.StatusForbidden, sent: 1,
		},
		{
			name: "one wrong client state beside an accepted one",
			errs: map[string]error{"sub-1": microsoft.ErrBadClientState},
			body: batchOf(known, other), want: http.StatusAccepted, sent: 2,
		},
		{
			name: "an unexpected failure",
			errs: map[string]error{"sub-1": errors.New("boom")},
			body: batchOf(known), want: http.StatusInternalServerError, sent: 1,
		},
		{name: "not json", body: `<xml/>`, want: http.StatusBadRequest},
		{name: "empty body", body: ``, want: http.StatusBadRequest},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			notifier := &graphNotifier{errs: tc.errs}
			_, base := testClient(t, build(t, graphDeps(t, notifier)))

			resp := postGraph(t, base, "", tc.body)

			if resp.StatusCode != tc.want {
				t.Errorf("status = %d, want %d", resp.StatusCode, tc.want)
			}
			if got := len(notifier.calls()); got != tc.sent {
				t.Errorf("notifier calls = %d, want %d", got, tc.sent)
			}
		})
	}
}

func TestMicrosoftWebhook_passesTheSubscriptionAndItsState(t *testing.T) {
	t.Parallel()

	notifier := &graphNotifier{}
	_, base := testClient(t, build(t, graphDeps(t, notifier)))

	postGraph(t, base, "", batchOf([2]string{"sub-1", "state-1"}))

	got := notifier.calls()
	if len(got) != 1 || got[0] != [2]string{"sub-1", "state-1"} {
		t.Errorf("notifier got %v", got)
	}
}

func TestMicrosoftWebhook_needsNeitherASessionNorACSRFToken(t *testing.T) {
	t.Parallel()

	_, base := testClient(t, build(t, graphDeps(t, &graphNotifier{})))

	if resp := postGraph(t, base, "", batchOf([2]string{"sub-1", "state-1"})); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", resp.StatusCode)
	}
}

func TestMicrosoftWebhook_isAbsentWithoutAConnector(t *testing.T) {
	t.Parallel()

	_, base := testClient(t, build(t, testDeps(t)))

	resp := postGraph(t, base, "?validationToken=abc", "")
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusAccepted {
		t.Fatalf("a deployment with no Microsoft connector answered %d", resp.StatusCode)
	}
}

func TestMicrosoftWebhook_answersOnlyPOST(t *testing.T) {
	t.Parallel()

	notifier := &graphNotifier{}
	_, base := testClient(t, build(t, graphDeps(t, notifier)))

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, base+httpapi.MicrosoftWebhookPath+"?validationToken=abc", http.NoBody)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	t.Cleanup(func() {
		_ = resp.Body.Close()
	})

	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusAccepted {
		t.Errorf("GET answered %d, want a refusal", resp.StatusCode)
	}
	if n := len(notifier.calls()); n != 0 {
		t.Errorf("notifier calls = %d, want 0", n)
	}
}

func TestNewHandler_neverMountsTheGraphWebhookWithoutALimiter(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		mutate func(*httpapi.WebhookLimits)
	}{
		{name: "no budget at all", mutate: func(l *httpapi.WebhookLimits) { *l = httpapi.WebhookLimits{} }},
		{name: "no channel burst", mutate: func(l *httpapi.WebhookLimits) { l.ChannelBurst = 0 }},
		{name: "no channel period", mutate: func(l *httpapi.WebhookLimits) { l.ChannelPer = 0 }},
		{name: "no global burst", mutate: func(l *httpapi.WebhookLimits) { l.GlobalBurst = 0 }},
		{name: "no global period", mutate: func(l *httpapi.WebhookLimits) { l.GlobalPer = 0 }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			deps := graphDeps(t, &graphNotifier{})
			tc.mutate(&deps.MicrosoftWebhookLimits)

			if _, err := httpapi.NewHandler(deps); !errors.Is(err, httpapi.ErrWebhookBudget) {
				t.Fatalf("NewHandler() error = %v, want ErrWebhookBudget", err)
			}
		})
	}

	t.Run("a deployment without Microsoft needs no budget", func(t *testing.T) {
		t.Parallel()

		deps := testDeps(t)
		deps.MicrosoftWebhookLimits = httpapi.WebhookLimits{}

		if _, err := httpapi.NewHandler(deps); err != nil {
			t.Fatalf("NewHandler() error = %v, want none without a push dependency", err)
		}
	})
}

func TestMicrosoftWebhook_limitsEachSubscriptionOnItsOwn(t *testing.T) {
	t.Parallel()

	notifier := &graphNotifier{}
	deps := graphDeps(t, notifier)
	deps.MicrosoftWebhookLimits.ChannelBurst = 2
	_, base := testClient(t, build(t, deps))

	for i := range 2 {
		if resp := postGraph(t, base, "", batchOf([2]string{"sub-a", "s"})); resp.StatusCode != http.StatusAccepted {
			t.Fatalf("notification %d status = %d, want 202", i+1, resp.StatusCode)
		}
	}
	if resp := postGraph(t, base, "", batchOf([2]string{"sub-a", "s"})); resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("status over the budget = %d, want 429", resp.StatusCode)
	}
	if got := len(notifier.calls()); got != 2 {
		t.Errorf("notifier calls = %d, want 2: a dropped notification must not reach it", got)
	}
	if resp := postGraph(t, base, "", batchOf([2]string{"sub-b", "s"})); resp.StatusCode != http.StatusAccepted {
		t.Errorf("other subscription status = %d, want 202", resp.StatusCode)
	}
}

func TestMicrosoftWebhook_limitsTheWholeRoute(t *testing.T) {
	t.Parallel()

	notifier := &graphNotifier{}
	deps := graphDeps(t, notifier)
	deps.MicrosoftWebhookLimits.GlobalBurst = 3
	_, base := testClient(t, build(t, deps))

	for i := range 2 {
		if resp := postGraph(t, base, "", batchOf([2]string{"sub-" + strconv.Itoa(i), "s"})); resp.StatusCode != http.StatusAccepted {
			t.Fatalf("notification %d status = %d, want 202", i+1, resp.StatusCode)
		}
	}
	// The handshake spends from the same route bucket.
	if resp := postGraph(t, base, "?validationToken=abc", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("handshake status = %d, want 200", resp.StatusCode)
	}

	over := postGraph(t, base, "", batchOf([2]string{"sub-new", "s"}))
	if over.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("status over the global budget = %d, want 429", over.StatusCode)
	}
	seconds, err := strconv.Atoi(over.Header.Get("Retry-After"))
	if err != nil || seconds < 1 {
		t.Errorf("Retry-After = %q, want whole seconds of at least 1", over.Header.Get("Retry-After"))
	}
	if got := len(notifier.calls()); got != 2 {
		t.Errorf("notifier calls = %d, want 2", got)
	}
}

func TestMicrosoftWebhook_readsAtMostOneHundredNotifications(t *testing.T) {
	t.Parallel()

	notifier := &graphNotifier{}
	_, base := testClient(t, build(t, graphDeps(t, notifier)))

	pairs := make([][2]string, 0, 150)
	for i := range 150 {
		pairs = append(pairs, [2]string{"sub-" + strconv.Itoa(i), "s"})
	}

	if resp := postGraph(t, base, "", batchOf(pairs...)); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", resp.StatusCode)
	}
	if got := len(notifier.calls()); got != 100 {
		t.Errorf("notifier calls = %d, want 100", got)
	}
}

func TestMicrosoftWebhook_boundsTheBody(t *testing.T) {
	t.Parallel()

	notifier := &graphNotifier{}
	_, base := testClient(t, build(t, graphDeps(t, notifier)))

	resp := postGraph(t, base, "", `{"value":[],"pad":"`+strings.Repeat("x", 300<<10)+`"}`)

	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("status = %d, want 413", resp.StatusCode)
	}
	if got := len(notifier.calls()); got != 0 {
		t.Errorf("notifier calls = %d, want 0 for an oversized request", got)
	}
}

// TestMicrosoftWebhook_neverEchoesTheClientState covers every answer the
// route can give: the client state reaches neither a response body, a
// response header nor the log.
func TestMicrosoftWebhook_neverEchoesTheClientState(t *testing.T) {
	t.Parallel()

	const secret = "state-must-not-leak-9f3a"

	outcomes := []struct {
		name string
		err  error
	}{
		{name: "accepted"},
		{name: "wrong client state", err: microsoft.ErrBadClientState},
		{name: "unknown subscription", err: microsoft.ErrUnknownSubscription},
		{name: "failure", err: errors.New("boom " + secret)},
	}

	for _, tc := range outcomes {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			logs := &lockedBuffer{}
			notifier := &graphNotifier{errs: map[string]error{"sub-1": tc.err}}
			deps := graphDeps(t, notifier)
			deps.Logger = logging.New(logs, slog.LevelDebug)
			_, base := testClient(t, build(t, deps))

			resp := postGraph(t, base, "", batchOf([2]string{"sub-1", secret}))
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}

			if strings.Contains(string(body), secret) {
				t.Error("the response body carries the client state")
			}
			for name, values := range resp.Header {
				if strings.Contains(strings.Join(values, ","), secret) {
					t.Errorf("response header %s carries the client state", name)
				}
			}
			if strings.Contains(logs.String(), secret) {
				t.Error("the log carries the client state")
			}
		})
	}
}

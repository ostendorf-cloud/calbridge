// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package httpapi_test

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/logging"

	"github.com/ostendorf-cloud/calbridge/internal/httpapi"
	"github.com/ostendorf-cloud/calbridge/internal/provider/google"
)

// fakeNotifier records what the route passed on and answers a canned error.
type fakeNotifier struct {
	mu  sync.Mutex
	got [][4]string
	err error
}

func (f *fakeNotifier) Notify(channelID, token, messageNumber, resourceState string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.got = append(f.got, [4]string{channelID, token, messageNumber, resourceState})

	return f.err
}

func (f *fakeNotifier) calls() [][4]string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([][4]string(nil), f.got...)
}

// lockedBuffer is a log sink the server goroutines and the test can both
// touch under the race detector.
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

// generousWebhookLimits is a budget no test about anything but the limiter
// can spend. The period is long, so no bucket refills while a test runs.
func generousWebhookLimits() httpapi.WebhookLimits {
	return httpapi.WebhookLimits{
		ChannelBurst: generousRateLimit,
		ChannelPer:   time.Hour,
		GlobalBurst:  generousRateLimit,
		GlobalPer:    time.Hour,
	}
}

// webhookDeps is testDeps with the push route mounted over notifier.
func webhookDeps(t *testing.T, notifier httpapi.PushNotifier) httpapi.Deps {
	t.Helper()

	deps := testDeps(t)
	deps.GooglePush = notifier
	deps.GoogleWebhookLimits = generousWebhookLimits()

	return deps
}

// postAs sends one notification the way Google does: no cookie, no CSRF
// token, the channel in headers. A nil body sends none.
func postAs(t *testing.T, base, channelID, token string, body io.Reader) *http.Response {
	t.Helper()

	if body == nil {
		body = http.NoBody
	}

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+httpapi.GoogleWebhookPath, body)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set(google.HeaderChannelID, channelID)
	req.Header.Set(google.HeaderChannelToken, token)
	req.Header.Set(google.HeaderMessageNumber, "4")
	req.Header.Set(google.HeaderResourceState, "exists")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("post notification: %v", err)
	}
	t.Cleanup(func() {
		_ = resp.Body.Close()
	})

	return resp
}

func postNotification(t *testing.T, base string) *http.Response {
	t.Helper()

	return postAs(t, base, "chan-1", "tok-1", nil)
}

func TestGoogleWebhook_AnswersByOutcome(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		err  error
		want int
	}{
		{name: "an accepted notification", want: http.StatusNoContent},
		{name: "a replay", err: google.ErrReplayedNotification, want: http.StatusNoContent},
		{name: "a wrong token", err: google.ErrBadChannelToken, want: http.StatusForbidden},
		// The answer to a channel that does not exist is the answer to one
		// that does, so a caller cannot probe for channel ids.
		{name: "an unknown channel", err: google.ErrUnknownChannel, want: http.StatusNoContent},
		{name: "an unexpected failure", err: errors.New("boom"), want: http.StatusInternalServerError},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			notifier := &fakeNotifier{err: tc.err}
			_, base := testClient(t, build(t, webhookDeps(t, notifier)))

			resp := postNotification(t, base)

			if resp.StatusCode != tc.want {
				t.Errorf("status = %d, want %d", resp.StatusCode, tc.want)
			}
			got := notifier.calls()
			if len(got) != 1 || got[0] != [4]string{"chan-1", "tok-1", "4", "exists"} {
				t.Errorf("notifier got %v", got)
			}
		})
	}
}

func TestGoogleWebhook_NeedsNeitherASessionNorACSRFToken(t *testing.T) {
	t.Parallel()

	notifier := &fakeNotifier{}
	// A client with no cookie jar and no token, as Google sends it.
	handlers := build(t, webhookDeps(t, notifier))
	_, base := testClient(t, handlers)

	if resp := postNotification(t, base); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", resp.StatusCode)
	}
}

func TestGoogleWebhook_IsAbsentWithoutAConnector(t *testing.T) {
	t.Parallel()

	_, base := testClient(t, build(t, testDeps(t)))

	if resp := postNotification(t, base); resp.StatusCode == http.StatusNoContent {
		t.Fatal("a deployment with no Google connector accepted a notification")
	}
}

func TestGoogleWebhook_AnswersOnlyPOST(t *testing.T) {
	t.Parallel()

	notifier := &fakeNotifier{}
	_, base := testClient(t, build(t, webhookDeps(t, notifier)))

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, base+httpapi.GoogleWebhookPath, http.NoBody)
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

	if len(notifier.calls()) != 0 {
		t.Error("a GET reached the notifier")
	}
}

// TestNewHandler_NeverMountsTheWebhookWithoutALimiter is the mount
// invariant: a Google push dependency with no usable budget is a build
// error, not an unthrottled public route.
func TestNewHandler_NeverMountsTheWebhookWithoutALimiter(t *testing.T) {
	t.Parallel()

	good := generousWebhookLimits()

	cases := []struct {
		name   string
		mutate func(*httpapi.WebhookLimits)
	}{
		{name: "no budget at all", mutate: func(l *httpapi.WebhookLimits) { *l = httpapi.WebhookLimits{} }},
		{name: "no channel burst", mutate: func(l *httpapi.WebhookLimits) { l.ChannelBurst = 0 }},
		{name: "a negative channel burst", mutate: func(l *httpapi.WebhookLimits) { l.ChannelBurst = -1 }},
		{name: "no channel period", mutate: func(l *httpapi.WebhookLimits) { l.ChannelPer = 0 }},
		{name: "no global burst", mutate: func(l *httpapi.WebhookLimits) { l.GlobalBurst = 0 }},
		{name: "no global period", mutate: func(l *httpapi.WebhookLimits) { l.GlobalPer = 0 }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			deps := webhookDeps(t, &fakeNotifier{})
			deps.GoogleWebhookLimits = good
			tc.mutate(&deps.GoogleWebhookLimits)

			_, err := httpapi.NewHandler(deps)
			if !errors.Is(err, httpapi.ErrWebhookBudget) {
				t.Fatalf("NewHandler() error = %v, want ErrWebhookBudget", err)
			}
		})
	}

	t.Run("a deployment without Google needs no budget", func(t *testing.T) {
		t.Parallel()

		deps := testDeps(t)
		deps.GoogleWebhookLimits = httpapi.WebhookLimits{}

		if _, err := httpapi.NewHandler(deps); err != nil {
			t.Fatalf("NewHandler() error = %v, want none without a push dependency", err)
		}
	})
}

func TestGoogleWebhook_LimitsEachChannelOnItsOwn(t *testing.T) {
	t.Parallel()

	notifier := &fakeNotifier{}
	deps := webhookDeps(t, notifier)
	deps.GoogleWebhookLimits.ChannelBurst = 2
	_, base := testClient(t, build(t, deps))

	for i := range 2 {
		if resp := postAs(t, base, "chan-a", "tok", nil); resp.StatusCode != http.StatusNoContent {
			t.Fatalf("notification %d status = %d, want 204", i+1, resp.StatusCode)
		}
	}

	over := postAs(t, base, "chan-a", "tok", nil)
	if over.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("status over the budget = %d, want 429", over.StatusCode)
	}
	seconds, err := strconv.Atoi(over.Header.Get("Retry-After"))
	if err != nil || seconds < 1 {
		t.Errorf("Retry-After = %q, want whole seconds of at least 1", over.Header.Get("Retry-After"))
	}

	if got := len(notifier.calls()); got != 2 {
		t.Errorf("notifier calls = %d, want 2: a refused request must not reach it", got)
	}

	// Another channel has a bucket of its own and is not slowed down.
	if resp := postAs(t, base, "chan-b", "tok", nil); resp.StatusCode != http.StatusNoContent {
		t.Errorf("other channel status = %d, want 204", resp.StatusCode)
	}
}

func TestGoogleWebhook_LimitsTheWholeRoute(t *testing.T) {
	t.Parallel()

	notifier := &fakeNotifier{}
	deps := webhookDeps(t, notifier)
	deps.GoogleWebhookLimits.GlobalBurst = 3
	_, base := testClient(t, build(t, deps))

	// Every request names a channel of its own, so no channel bucket is
	// ever empty: only the global one can refuse.
	for i := range 3 {
		resp := postAs(t, base, "chan-"+strconv.Itoa(i), "tok", nil)
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("notification %d status = %d, want 204", i+1, resp.StatusCode)
		}
	}

	over := postAs(t, base, "chan-new", "tok", nil)
	if over.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("status over the global budget = %d, want 429", over.StatusCode)
	}
	if over.Header.Get("Retry-After") == "" {
		t.Error("Retry-After is empty on a 429")
	}

	if got := len(notifier.calls()); got != 3 {
		t.Errorf("notifier calls = %d, want 3", got)
	}
}

func TestGoogleWebhook_ADrainedChannelSpendsNothingGlobal(t *testing.T) {
	t.Parallel()

	notifier := &fakeNotifier{}
	deps := webhookDeps(t, notifier)
	deps.GoogleWebhookLimits.ChannelBurst = 1
	deps.GoogleWebhookLimits.GlobalBurst = 2
	_, base := testClient(t, build(t, deps))

	if resp := postAs(t, base, "chan-a", "tok", nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("first status = %d, want 204", resp.StatusCode)
	}
	// A flood on one channel is stopped by its own bucket ...
	for range 20 {
		if resp := postAs(t, base, "chan-a", "tok", nil); resp.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("flood status = %d, want 429", resp.StatusCode)
		}
	}
	// ... and leaves the route's own budget for everyone else.
	if resp := postAs(t, base, "chan-b", "tok", nil); resp.StatusCode != http.StatusNoContent {
		t.Errorf("other channel status = %d, want 204 from the unspent global budget", resp.StatusCode)
	}
}

func TestGoogleWebhook_JunkChannelIDsShareOneBucket(t *testing.T) {
	t.Parallel()

	notifier := &fakeNotifier{}
	deps := webhookDeps(t, notifier)
	deps.GoogleWebhookLimits.ChannelBurst = 1
	_, base := testClient(t, build(t, deps))

	first := strings.Repeat("a", 200)
	second := strings.Repeat("b", 200)

	if resp := postAs(t, base, first, "tok", nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("first long id status = %d, want 204", resp.StatusCode)
	}
	// A different over-long id is not a bucket of its own, or a flood of
	// them would grow the key set without bound.
	if resp := postAs(t, base, second, "tok", nil); resp.StatusCode != http.StatusTooManyRequests {
		t.Errorf("second long id status = %d, want 429", resp.StatusCode)
	}
	// The empty id is the same bucket.
	if resp := postAs(t, base, "", "tok", nil); resp.StatusCode != http.StatusTooManyRequests {
		t.Errorf("empty id status = %d, want 429", resp.StatusCode)
	}
	// A real channel is untouched.
	if resp := postAs(t, base, "chan-1", "tok", nil); resp.StatusCode != http.StatusNoContent {
		t.Errorf("real channel status = %d, want 204", resp.StatusCode)
	}
}

func TestGoogleWebhook_BoundsTheBody(t *testing.T) {
	t.Parallel()

	t.Run("refuses a body that declares more than the bound", func(t *testing.T) {
		t.Parallel()

		notifier := &fakeNotifier{}
		_, base := testClient(t, build(t, webhookDeps(t, notifier)))

		resp := postAs(t, base, "chan-1", "tok-1", strings.NewReader(strings.Repeat("x", 4096)))

		if resp.StatusCode != http.StatusRequestEntityTooLarge {
			t.Errorf("status = %d, want 413", resp.StatusCode)
		}
		if got := len(notifier.calls()); got != 0 {
			t.Errorf("notifier calls = %d, want 0 for an oversized request", got)
		}
	})

	t.Run("a small body is no reason to refuse", func(t *testing.T) {
		t.Parallel()

		notifier := &fakeNotifier{}
		_, base := testClient(t, build(t, webhookDeps(t, notifier)))

		resp := postAs(t, base, "chan-1", "tok-1", strings.NewReader("{}"))

		if resp.StatusCode != http.StatusNoContent {
			t.Errorf("status = %d, want 204", resp.StatusCode)
		}
	})
}

// TestGoogleWebhook_NeverEchoesTheToken covers every answer the route can
// give: the token reaches neither a response body, a response header nor
// the log.
func TestGoogleWebhook_NeverEchoesTheToken(t *testing.T) {
	t.Parallel()

	const secret = "tok-must-not-leak-9f3a"

	outcomes := []struct {
		name string
		err  error
	}{
		{name: "accepted"},
		{name: "replay", err: google.ErrReplayedNotification},
		{name: "wrong token", err: google.ErrBadChannelToken},
		{name: "unknown channel", err: google.ErrUnknownChannel},
		{name: "failure", err: errors.New("boom " + secret)},
	}

	for _, tc := range outcomes {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			logs := &lockedBuffer{}
			notifier := &fakeNotifier{err: tc.err}
			deps := webhookDeps(t, notifier)
			deps.Logger = logging.New(logs, slog.LevelDebug)
			_, base := testClient(t, build(t, deps))

			resp := postAs(t, base, "chan-1", secret, nil)
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}

			if strings.Contains(string(body), secret) {
				t.Error("the response body carries the token")
			}
			for name, values := range resp.Header {
				if strings.Contains(strings.Join(values, ","), secret) {
					t.Errorf("response header %s carries the token", name)
				}
			}
			if strings.Contains(logs.String(), secret) {
				t.Errorf("the log carries the token: %s", logs.String())
			}
		})
	}

	t.Run("refused over the limit", func(t *testing.T) {
		t.Parallel()

		logs := &lockedBuffer{}
		deps := webhookDeps(t, &fakeNotifier{})
		deps.Logger = logging.New(logs, slog.LevelDebug)
		deps.GoogleWebhookLimits.ChannelBurst = 1
		_, base := testClient(t, build(t, deps))

		_ = postAs(t, base, "chan-1", secret, nil)
		resp := postAs(t, base, "chan-1", secret, nil)
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}

		if resp.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("status = %d, want 429", resp.StatusCode)
		}
		if strings.Contains(string(body), secret) || strings.Contains(logs.String(), secret) {
			t.Error("a refused request leaked the token into its body or the log")
		}
	})
}

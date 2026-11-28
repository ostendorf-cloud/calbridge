// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package httpapi_test

import (
	"errors"
	"net/http"
	"sync"
	"testing"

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

func postNotification(t *testing.T, base string) *http.Response {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+httpapi.GoogleWebhookPath, http.NoBody)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set(google.HeaderChannelID, "chan-1")
	req.Header.Set(google.HeaderChannelToken, "tok-1")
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
		{name: "an unknown channel", err: google.ErrUnknownChannel, want: http.StatusNotFound},
		{name: "an unexpected failure", err: errors.New("boom"), want: http.StatusInternalServerError},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			notifier := &fakeNotifier{err: tc.err}
			deps := testDeps(t)
			deps.GooglePush = notifier
			_, base := testClient(t, build(t, deps))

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
	deps := testDeps(t)
	deps.GooglePush = notifier
	// A client with no cookie jar and no token, as Google sends it.
	handlers := build(t, deps)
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
	deps := testDeps(t)
	deps.GooglePush = notifier
	_, base := testClient(t, build(t, deps))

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

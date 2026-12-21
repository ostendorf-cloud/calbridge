// SPDX-License-Identifier: Elastic-2.0

package push_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/push"
)

func TestVerify(t *testing.T) {
	e := newEnv(t)
	cal := e.source(t, "src")
	live := e.channel(t, cal, "right-token", "res-1", t0.Add(time.Hour))
	expired := e.channel(t, cal, "right-token", "res-1", t0.Add(-time.Minute))
	c := &push.Channels{Pool: e.api, Now: e.clock.now}

	tests := []struct {
		name string
		n    push.Notification
		want bool
	}{
		{"valid", push.Notification{ChannelID: live.String(), Token: "right-token", ResourceID: "res-1"}, true},
		{"wrong token", push.Notification{ChannelID: live.String(), Token: "wrong-token", ResourceID: "res-1"}, false},
		{"no token", push.Notification{ChannelID: live.String(), ResourceID: "res-1"}, false},
		{"wrong resource ID", push.Notification{ChannelID: live.String(), Token: "right-token", ResourceID: "res-2"}, false},
		{"no resource ID", push.Notification{ChannelID: live.String(), Token: "right-token"}, false},
		{"expired channel", push.Notification{ChannelID: expired.String(), Token: "right-token", ResourceID: "res-1"}, false},
		{"unknown channel", push.Notification{ChannelID: uuid.NewString(), Token: "right-token", ResourceID: "res-1"}, false},
		{"nil UUID", push.Notification{ChannelID: uuid.Nil.String(), Token: "right-token", ResourceID: "res-1"}, false},
		{"malformed channel ID", push.Notification{ChannelID: "not-a-uuid", Token: "right-token", ResourceID: "res-1"}, false},
		{"empty channel ID", push.Notification{Token: "right-token", ResourceID: "res-1"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotCal, gotOrg, ok, err := c.Verify(t.Context(), tt.n)
			if err != nil {
				t.Fatal(err)
			}
			if ok != tt.want {
				t.Fatalf("ok = %v, want %v", ok, tt.want)
			}
			if ok && (gotCal != cal || gotOrg != e.org) {
				t.Errorf("calendar = %v, organization = %v, want %v, %v", gotCal, gotOrg, cal, e.org)
			}
			if !ok && (gotCal != uuid.Nil || gotOrg != uuid.Nil) {
				t.Errorf("a refused notification returned %v, %v", gotCal, gotOrg)
			}
		})
	}
}

func TestVerifyTheChannelEndsAtItsExpiry(t *testing.T) {
	e := newEnv(t)
	cal := e.source(t, "src")
	id := e.channel(t, cal, "tok", "res", t0.Add(time.Hour))
	c := &push.Channels{Pool: e.api, Now: e.clock.now}
	n := push.Notification{ChannelID: id.String(), Token: "tok", ResourceID: "res"}

	e.clock.set(t0.Add(time.Hour - time.Second))
	if _, _, ok, err := c.Verify(t.Context(), n); err != nil || !ok {
		t.Fatalf("a second before the end: ok = %v, %v", ok, err)
	}
	e.clock.set(t0.Add(time.Hour))
	if _, _, ok, err := c.Verify(t.Context(), n); err != nil || ok {
		t.Fatalf("at the end: ok = %v, %v", ok, err)
	}
}

func TestRenewAt(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		lifetime time.Duration
		margin   time.Duration
	}{
		{"seven days: a day", 7 * 24 * time.Hour, 24 * time.Hour},
		{"two days: a day", 48 * time.Hour, 24 * time.Hour},
		{"thirty hours: half", 30 * time.Hour, 15 * time.Hour},
		{"two hours: half", 2 * time.Hour, time.Hour},
		{"no lifetime", 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			expires := t0.Add(tt.lifetime)
			if got := push.RenewAt(t0, expires); !got.Equal(expires.Add(-tt.margin)) {
				t.Errorf("RenewAt = %v, want %v", got, expires.Add(-tt.margin))
			}
		})
	}
	if got := push.RenewAt(t0, t0.Add(-time.Hour)); got.After(t0) {
		t.Errorf("RenewAt of a channel that ended = %v", got)
	}
}

func TestTokens(t *testing.T) {
	t.Parallel()

	a, b := push.NewToken(), push.NewToken()
	if a == b || len(a) != 43 {
		t.Errorf("tokens = %q, %q, want two different 43 character tokens", a, b)
	}
	if h := push.HashToken(a); len(h) != 32 || string(h) == a {
		t.Errorf("hash = %x", h)
	}
}

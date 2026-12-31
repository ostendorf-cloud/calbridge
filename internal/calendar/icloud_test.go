// SPDX-License-Identifier: Elastic-2.0

package calendar_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/calendar"
	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
)

const (
	applePassword = "abcd-efgh-ijkl-mnop"
	appleID       = "anna@icloud.example"
)

func appleCredential(password string) connector.Credential {
	return connector.Credential{
		Username: appleID, AccessToken: config.Secret(password),
		Expiry: time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC), Scopes: []string{},
	}
}

var appleAccount = connector.Account{ID: "/1234/principal/", Email: appleID}

// claimCredential claims the one due grant of the providers and returns its credential.
func claimCredential(t *testing.T, s *calendar.Store) (connector.Credential, calendar.Grant) {
	t.Helper()
	var cred connector.Credential
	var grant calendar.Grant
	_, ok, err := s.Claim(t.Context(), calendar.ClaimOptions{Providers: []string{"icloud"}, DueBefore: testNow, Now: testNow}, func(_ context.Context, w *calendar.Work) error {
		var err error
		cred, err = w.Credential()
		grant = w.Grant()
		return err
	})
	if err != nil || !ok {
		t.Fatalf("Claim = %v, %v", ok, err)
	}
	return cred, grant
}

func TestICloudCredentialRoundTrip(t *testing.T) {
	e := newEnv(t, oneKey(t))
	p := e.person(t)
	id, err := e.Store.CreateGrantWith(t.Context(), p.Org, p.Account, "icloud", appleAccount, appleCredential(applePassword),
		calendar.GrantOptions{DefaultPollInterval: 15 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	row, err := sqlcgen.New(e.Pool).GetGrant(t.Context(), sqlcgen.GetGrantParams{ID: id, OrganizationID: p.Org})
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{applePassword, appleID, "username", "password"} {
		if bytes.Contains(row.CredentialCiphertext, []byte(secret)) {
			t.Errorf("the ciphertext holds %q", secret)
		}
	}
	if row.Provider != "icloud" || row.ProviderAccountID != "/1234/principal/" || row.ProviderEmail != appleID ||
		len(row.Scopes) != 0 || row.PollIntervalSeconds == nil || *row.PollIntervalSeconds != 900 {
		t.Errorf("row = %+v", row)
	}
	cred, g := claimCredential(t, e.Store)
	if cred.Username != appleID || cred.AccessToken.Reveal() != applePassword || g.PollInterval != 15*time.Minute {
		t.Errorf("credential = %+v, interval %v", cred, g.PollInterval)
	}
}

func TestICloudGrantInterval(t *testing.T) {
	e := newEnv(t, oneKey(t))
	p := e.person(t)
	create := func(opts calendar.GrantOptions) (uuid.UUID, error) {
		return e.Store.CreateGrantWith(t.Context(), p.Org, p.Account, "icloud", appleAccount, appleCredential(applePassword), opts)
	}
	for _, d := range []time.Duration{time.Minute, 299 * time.Second, 24*time.Hour + time.Second} {
		if _, err := create(calendar.GrantOptions{PollInterval: d}); !errors.Is(err, calendar.ErrInterval) {
			t.Errorf("interval %v: err = %v", d, err)
		}
	}
	id, err := create(calendar.GrantOptions{PollInterval: time.Hour, DefaultPollInterval: 15 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if g, _ := e.Store.GetGrant(t.Context(), p.Org, id); g.PollInterval != time.Hour {
		t.Errorf("interval = %v, want the one asked for", g.PollInterval)
	}
	// Connecting again without an interval keeps it.
	if _, err := create(calendar.GrantOptions{DefaultPollInterval: 15 * time.Minute}); err != nil {
		t.Fatal(err)
	}
	if g, _ := e.Store.GetGrant(t.Context(), p.Org, id); g.PollInterval != time.Hour {
		t.Errorf("interval = %v, want it kept", g.PollInterval)
	}

	for _, d := range []time.Duration{5 * time.Minute, 24 * time.Hour} {
		if err := e.Store.SetPollInterval(t.Context(), p.Org, id, d); err != nil {
			t.Errorf("SetPollInterval(%v) = %v", d, err)
		}
	}
	for _, d := range []time.Duration{0, time.Minute, 24*time.Hour + time.Second} {
		if err := e.Store.SetPollInterval(t.Context(), p.Org, id, d); !errors.Is(err, calendar.ErrInterval) {
			t.Errorf("SetPollInterval(%v) = %v, want ErrInterval", d, err)
		}
	}
	other := e.person(t)
	if err := e.Store.SetPollInterval(t.Context(), other.Org, id, time.Hour); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("another organization: err = %v", err)
	}
	if err := e.Store.ResetPollInterval(t.Context(), other.Org, id); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("reset from another organization: err = %v", err)
	}
	if g, _ := e.Store.GetGrant(t.Context(), p.Org, id); g.PollInterval != 24*time.Hour {
		t.Errorf("interval = %v", g.PollInterval)
	}
	if err := e.Store.ResetPollInterval(t.Context(), p.Org, id); err != nil {
		t.Fatal(err)
	}
	if g, err := e.Store.GetGrant(t.Context(), p.Org, id); err != nil || g.PollInterval != 0 {
		t.Fatalf("after reset: interval = %v, err = %v", g.PollInterval, err)
	}
}

func TestReplaceCredential(t *testing.T) {
	e := newEnv(t, oneKey(t))
	p := e.person(t)
	id, err := e.Store.CreateGrantWith(t.Context(), p.Org, p.Account, "icloud", appleAccount, appleCredential("old-password"),
		calendar.GrantOptions{PollInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	// The poller found the password rejected.
	if _, err := e.Pool.Exec(t.Context(), `UPDATE calendar_grants SET status = 'needs_attention', status_reason = 'reauthorize' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}

	// Another account: refused, and nothing changes.
	other := connector.Account{ID: "/9999/principal/", Email: "someone@icloud.example"}
	if err := e.Store.ReplaceCredential(t.Context(), p.Org, p.Account, id, other, appleCredential("other-password")); !errors.Is(err, calendar.ErrAccountMismatch) {
		t.Fatalf("mismatch: err = %v", err)
	}
	if g, _ := e.Store.GetGrant(t.Context(), p.Org, id); g.Status != calendar.StatusNeedsAttention || g.StatusReason != "reauthorize" {
		t.Errorf("after a mismatch: %+v", g)
	}
	// Another organization does not see the grant.
	stranger := e.person(t)
	if err := e.Store.ReplaceCredential(t.Context(), stranger.Org, stranger.Account, id, appleAccount, appleCredential("x")); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("another organization: err = %v", err)
	}
	if err := e.Store.ReplaceCredential(t.Context(), p.Org, p.Account, uuid.New(), appleAccount, appleCredential("x")); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("unknown grant: err = %v", err)
	}

	if err := e.Store.ReplaceCredential(t.Context(), p.Org, p.Account, id, appleAccount, appleCredential("new-password")); err != nil {
		t.Fatal(err)
	}
	g, err := e.Store.GetGrant(t.Context(), p.Org, id)
	if err != nil || g.Status != calendar.StatusOK || g.StatusReason != "" || g.PollInterval != time.Hour {
		t.Errorf("after the replace: %+v, %v", g, err)
	}
	// The grant is polled again, with the new password.
	cred, _ := claimCredential(t, e.Store)
	if cred.AccessToken.Reveal() != "new-password" || cred.Username != appleID {
		t.Errorf("credential = %+v", cred)
	}
}

func TestListGrantViews(t *testing.T) {
	e := newEnv(t, oneKey(t))
	p := e.person(t)
	id, err := e.Store.CreateGrantWith(t.Context(), p.Org, p.Account, "icloud", appleAccount, appleCredential(applePassword),
		calendar.GrantOptions{DefaultPollInterval: 15 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	var first uuid.UUID
	if _, _, err := e.Store.Claim(t.Context(), calendar.ClaimOptions{Providers: []string{"icloud"}, DueBefore: testNow, Now: testNow}, func(ctx context.Context, w *calendar.Work) error {
		if err := w.SyncCalendars(ctx, []connector.Calendar{
			{ID: "/1234/calendars/home/", Name: "Home", Color: "#FF2968", Role: connector.RoleOwner},
			{ID: "/1234/calendars/family/", Name: "Family", Role: connector.RoleReader},
		}, testNow); err != nil {
			return err
		}
		tracked, err := w.TrackedCalendars(ctx)
		if err != nil || len(tracked) != 1 {
			return errors.Join(err, errors.New("want one tracked calendar"))
		}
		first = tracked[0].ID
		return w.SaveSyncError(ctx, first, connector.CodeForbidden)
	}); err != nil {
		t.Fatal(err)
	}

	views, err := e.Store.ListGrants(t.Context(), p.Org)
	if err != nil || len(views) != 1 {
		t.Fatalf("ListGrants = %v, %v", views, err)
	}
	v := views[0]
	if v.Grant.ID != id || v.Grant.PollInterval != 15*time.Minute || len(v.Calendars) != 2 {
		t.Fatalf("view = %+v", v)
	}
	if c := v.Calendars[0]; c.ID != first || c.Name != "Home" || c.AccessRole != "owner" || !c.Tracked || c.LastErrorCode != "forbidden" {
		t.Errorf("calendar = %+v", c)
	}
	if c := v.Calendars[1]; c.Tracked || c.LastErrorCode != "" {
		t.Errorf("calendar = %+v", c)
	}
	one, err := e.Store.GetGrantView(t.Context(), p.Org, id)
	if err != nil || len(one.Calendars) != 2 {
		t.Errorf("GetGrantView = %+v, %v", one, err)
	}
	stranger := e.person(t)
	if _, err := e.Store.GetGrantView(t.Context(), stranger.Org, id); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("another organization: err = %v", err)
	}
	if v, err := e.Store.ListGrants(t.Context(), stranger.Org); err != nil || len(v) != 0 {
		t.Errorf("another organization lists %v, %v", v, err)
	}
}

// TestClaimUsesTheIntervalOfTheGrant: a grant with its own interval is due when its calendars were
// read that long ago, and a grant without one follows DueBefore.
func TestClaimUsesTheIntervalOfTheGrant(t *testing.T) {
	e := newEnv(t, oneKey(t))
	p := e.person(t)
	custom, err := e.Store.CreateGrantWith(t.Context(), p.Org, p.Account, "icloud", appleAccount, appleCredential(applePassword),
		calendar.GrantOptions{PollInterval: 15 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	server, err := e.Store.CreateGrant(t.Context(), p.Org, p.Account, "google", connector.Account{ID: "sub-1", Email: "a@example.org"}, credential("g"))
	if err != nil {
		t.Fatal(err)
	}
	// Both were read at testNow.
	for _, provider := range []string{"icloud", "google"} {
		if _, _, err := e.Store.Claim(t.Context(), calendar.ClaimOptions{Providers: []string{provider}, Now: testNow}, func(ctx context.Context, w *calendar.Work) error {
			if err := w.SyncCalendars(ctx, []connector.Calendar{{ID: "c1", Name: "C", Role: connector.RoleOwner}}, testNow); err != nil {
				return err
			}
			if err := w.CalendarsPolled(ctx); err != nil {
				return err
			}
			tr, err := w.TrackedCalendars(ctx)
			if err != nil {
				return err
			}
			return w.SaveSync(ctx, tr[0].ID, connector.Cursor{Token: "t"}, nil)
		}); err != nil {
			t.Fatal(err)
		}
	}

	slack := 2*time.Minute + 30*time.Second // half of a tick of 5 minutes
	tests := []struct {
		name       string
		after      time.Duration
		wantCustom bool
		wantServer bool
	}{
		{"1 minute later", time.Minute, false, false},
		{"one tick later: the server interval (5 minutes, with the half tick) is over, 15 minutes is not", 5 * time.Minute, false, true},
		{"10 minutes later", 10 * time.Minute, false, true},
		{"just under 15 minutes less the slack", 12*time.Minute + 29*time.Second, false, true},
		{"15 minutes later", 15 * time.Minute, true, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			now := testNow.Add(tc.after)
			due := map[uuid.UUID]bool{}
			var skip []uuid.UUID
			for range 3 {
				id, ok, err := e.Store.Claim(t.Context(), calendar.ClaimOptions{
					Providers: []string{"icloud", "google"}, Skip: skip, Now: now, Slack: slack, DueBefore: now.Add(-slack),
				}, func(context.Context, *calendar.Work) error { return nil })
				if err != nil {
					t.Fatal(err)
				}
				if !ok {
					break
				}
				due[id] = true
				skip = append(skip, id)
			}
			if due[custom] != tc.wantCustom || due[server] != tc.wantServer {
				t.Errorf("due = %v, want the iCloud grant %v and the Google grant %v", due, tc.wantCustom, tc.wantServer)
			}
		})
	}
}

// TestGrantThatNeedsAttentionIsNotClaimed: the poller leaves a rejected password alone until the
// person replaces it.
func TestGrantThatNeedsAttentionIsNotClaimed(t *testing.T) {
	e := newEnv(t, oneKey(t))
	p := e.person(t)
	id, err := e.Store.CreateGrant(t.Context(), p.Org, p.Account, "icloud", appleAccount, appleCredential(applePassword))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := e.Store.Claim(t.Context(), calendar.ClaimOptions{Providers: []string{"icloud"}, Now: testNow}, func(ctx context.Context, w *calendar.Work) error {
		return w.NeedsAttention(ctx, "reauthorize")
	}); err != nil || !ok {
		t.Fatalf("Claim = %v, %v", ok, err)
	}
	_, ok, err := e.Store.Claim(t.Context(), calendar.ClaimOptions{Providers: []string{"icloud"}, Now: testNow.Add(24 * time.Hour), DueBefore: testNow.Add(24 * time.Hour)}, func(context.Context, *calendar.Work) error { return nil })
	if err != nil || ok {
		t.Fatalf("a grant that needs attention was claimed: %v, %v", ok, err)
	}
	if err := e.Store.ReplaceCredential(t.Context(), p.Org, p.Account, id, appleAccount, appleCredential("fresh")); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := e.Store.Claim(t.Context(), calendar.ClaimOptions{Providers: []string{"icloud"}, Now: testNow}, func(context.Context, *calendar.Work) error { return nil }); err != nil || !ok {
		t.Fatalf("the replaced grant was not claimed: %v, %v", ok, err)
	}
}

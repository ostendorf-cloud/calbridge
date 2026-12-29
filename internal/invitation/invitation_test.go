// SPDX-License-Identifier: Elastic-2.0

package invitation_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest/legacy"
	"github.com/ostendorf-cloud/calbridge/internal/invitation"
)

func TestNormalizeEmail(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in   string
		want string
		ok   bool
	}{
		{"a@example.org", "a@example.org", true},
		{"  Anna.Muster@Example.ORG \n", "anna.muster@example.org", true},
		{"a+tag@example.org", "a+tag@example.org", true},
		{"", "", false},
		{"   ", "", false},
		{"no-at-sign", "", false},
		{"@example.org", "", false},
		{"a@", "", false},
		{"Anna <a@example.org>", "", false},
		{"<a@example.org>", "", false},
		{"a@example.org, b@example.org", "", false},
		{"a b@example.org", "", false},
		{strings.Repeat("a", 250) + "@example.org", "", false},
	}
	for _, tt := range tests {
		got, err := invitation.NormalizeEmail(tt.in)
		if tt.ok {
			if err != nil || got != tt.want {
				t.Errorf("NormalizeEmail(%q) = %q, %v, want %q", tt.in, got, err, tt.want)
			}
			continue
		}
		if !errors.Is(err, invitation.ErrEmail) {
			t.Errorf("NormalizeEmail(%q) = %q, %v, want ErrEmail", tt.in, got, err)
		}
	}
}

func TestStateOfInvitation(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	later, earlier := now.Add(time.Hour), now.Add(-time.Hour)
	account := uuid.New()
	tests := []struct {
		name string
		inv  invitation.Invitation
		want invitation.State
	}{
		{"pending", invitation.Invitation{ExpiresAt: later}, invitation.StatePending},
		{"expired", invitation.Invitation{ExpiresAt: earlier}, invitation.StateExpired},
		{"expires exactly now", invitation.Invitation{ExpiresAt: now}, invitation.StateExpired},
		{"used", invitation.Invitation{ExpiresAt: later, UsedAt: &earlier, UsedByAccountID: &account}, invitation.StateUsed},
		{"used and later expired", invitation.Invitation{ExpiresAt: earlier, UsedAt: &earlier, UsedByAccountID: &account}, invitation.StateUsed},
		{"revoked", invitation.Invitation{ExpiresAt: later, RevokedAt: &earlier}, invitation.StateRevoked},
		{"revoked and expired", invitation.Invitation{ExpiresAt: earlier, RevokedAt: &earlier}, invitation.StateRevoked},
	}
	for _, tt := range tests {
		if got := tt.inv.State(now); got != tt.want {
			t.Errorf("%s: State = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestTimeToLiveBounds(t *testing.T) {
	t.Parallel()

	// Create checks its arguments before it touches the database, so a Service
	// without a pool is enough for the refusals.
	svc := &legacy.Service{}
	tests := []struct {
		name  string
		email string
		note  string
		ttl   time.Duration
		want  error
	}{
		{"ttl too short", "a@example.org", "", 30 * time.Second, invitation.ErrTTL},
		{"ttl negative", "a@example.org", "", -time.Hour, invitation.ErrTTL},
		{"ttl above 90 days", "a@example.org", "", invitation.MaxTTL + time.Second, invitation.ErrTTL},
		{"bad e-mail", "nope", "", 0, invitation.ErrEmail},
		{"note too long", "a@example.org", strings.Repeat("n", 501), 0, invitation.ErrNote},
		{"note with a null byte", "a@example.org", "a\x00b", 0, invitation.ErrNote},
	}
	for _, tt := range tests {
		_, err := svc.Create(t.Context(), tt.email, tt.note, tt.ttl)
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: Create error = %v, want %v", tt.name, err, tt.want)
		}
	}
}

func TestDefaults(t *testing.T) {
	t.Parallel()

	if invitation.DefaultTTL != 14*24*time.Hour {
		t.Errorf("DefaultTTL = %s, want 14 days", invitation.DefaultTTL)
	}
	if invitation.MaxTTL != 90*24*time.Hour {
		t.Errorf("MaxTTL = %s, want 90 days", invitation.MaxTTL)
	}
}

// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bytes"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/invitation"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
	"github.com/ostendorf-cloud/calbridge/internal/httpserver"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
)

// TestInviteAgainstTheStore runs create, list and revoke against a real database, and checks
// that the database holds the hash of the token and nothing else of it.
func TestInviteAgainstTheStore(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), dbtest.APIURL(dbtest.NewMigrated(t)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	const app = "https://app.example.com"

	service, err := signin.New(t.Context(), pool, pool, config.Config{AppURL: app, AllowedOrigins: []string{app}}, httpserver.AccountLimits(20), nil)
	if err != nil {
		t.Fatal(err)
	}
	svc := operatorInvitations{pool, service.Shared}
	var out bytes.Buffer
	if err := runInvite(t.Context(), svc, app, []string{"create", "--email", "Anna@Example.org", "--note", "for Anna"}, &out); err != nil {
		t.Fatalf("create: %v", err)
	}
	link := strings.TrimSpace(out.String())
	match := regexp.MustCompile(`^https://app\.example\.com/invite#([A-Za-z0-9_-]{43})$`).FindStringSubmatch(link)
	if match == nil {
		t.Fatalf("the link %q has the wrong form", link)
	}
	token := match[1]

	var stored int
	err = pool.QueryRow(t.Context(), `SELECT count(*) FROM accounts_go.invitations
		WHERE position($1 in email_key || payload::text || encode(token_hash, 'hex') || encode(token_hash, 'base64')) > 0`, token).Scan(&stored)
	if err != nil || stored != 0 {
		t.Errorf("the token is stored: %d, %v", stored, err)
	}

	out.Reset()
	if err := runInvite(t.Context(), svc, app, []string{"list"}, &out); err != nil {
		t.Fatalf("list: %v", err)
	}
	if !strings.Contains(out.String(), "anna@example.org") || !strings.Contains(out.String(), "pending") || strings.Contains(out.String(), token) {
		t.Errorf("list output:\n%s", out.String())
	}

	list, err := svc.List(t.Context())
	if err != nil || len(list) != 1 {
		t.Fatalf("List = %v, %v", list, err)
	}
	out.Reset()
	if err := runInvite(t.Context(), svc, app, []string{"revoke", list[0].ID.String()}, &out); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	out.Reset()
	if err := runInvite(t.Context(), svc, app, []string{"list"}, &out); err != nil || !strings.Contains(out.String(), "revoked") {
		t.Errorf("list after revoke: %v\n%s", err, out.String())
	}
}

func TestTimeToLiveBounds(t *testing.T) {
	t.Parallel()

	// Create checks its arguments before it touches the database, so a Service
	// without a pool is enough for the refusals.
	svc := operatorInvitations{}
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
		{"bad e-mail", "nope", "", time.Hour, invitation.ErrEmail},
		{"note too long", "a@example.org", strings.Repeat("n", 501), time.Hour, invitation.ErrNote},
		{"note with a null byte", "a@example.org", "a\x00b", time.Hour, invitation.ErrNote},
	}
	for _, tt := range tests {
		_, err := svc.Create(t.Context(), tt.email, tt.note, tt.ttl)
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: Create error = %v, want %v", tt.name, err, tt.want)
		}
	}
}

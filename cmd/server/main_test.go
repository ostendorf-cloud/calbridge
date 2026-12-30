// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
	"github.com/ostendorf-cloud/calbridge/internal/invitation"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Run(m))
}

func TestRunVersionAndUsage(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantCode int
		wantOut  string
		wantErr  string
	}{
		{"version", []string{"version"}, 0, "calbridge dev (unknown)", ""},
		{"version flag", []string{"--version"}, 0, "calbridge dev (unknown)", ""},
		{"help", []string{"help"}, 0, "usage: calbridge-server", ""},
		{"unknown command", []string{"frobnicate"}, 2, "", "usage: calbridge-server"},
		{"extra argument", []string{"migrate", "now"}, 2, "", "usage: calbridge-server"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(tt.args, &stdout, &stderr); code != tt.wantCode {
				t.Fatalf("code = %d, want %d (stderr: %s)", code, tt.wantCode, stderr.String())
			}
			if !strings.Contains(stdout.String(), tt.wantOut) {
				t.Errorf("stdout = %q, want it to contain %q", stdout.String(), tt.wantOut)
			}
			if !strings.Contains(stderr.String(), tt.wantErr) {
				t.Errorf("stderr = %q, want it to contain %q", stderr.String(), tt.wantErr)
			}
		})
	}
}

func TestRunNeedsConfiguration(t *testing.T) {
	t.Setenv("CALBRIDGE_DATABASE_URL", "")
	t.Setenv("CALBRIDGE_DATABASE_URL_FILE", "")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"migrate"}, &stdout, &stderr); code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	if !strings.Contains(stdout.String(), "CALBRIDGE_DATABASE_URL: is required") {
		t.Errorf("the log does not name the missing setting: %s", stdout.String())
	}
}

func TestMigrateNeedsTheMigrationURL(t *testing.T) {
	t.Setenv("CALBRIDGE_DATABASE_URL", "postgres://api@127.0.0.1:1/c")
	t.Setenv("CALBRIDGE_DATABASE_URL_FILE", "")
	t.Setenv("CALBRIDGE_MIGRATION_DATABASE_URL", "")
	t.Setenv("CALBRIDGE_MIGRATION_DATABASE_URL_FILE", "")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"migrate"}, &stdout, &stderr); code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	if !strings.Contains(stdout.String(), "CALBRIDGE_MIGRATION_DATABASE_URL: is required") {
		t.Errorf("the log does not name the missing setting: %s", stdout.String())
	}
}

// fakeInviter records what the command asks for.
type fakeInviter struct {
	created []string
	list    []invitation.Invitation
	revoked []uuid.UUID
	err     error
}

func (f *fakeInviter) Create(_ context.Context, email, note string, ttl time.Duration) (invitation.Created, error) {
	if f.err != nil {
		return invitation.Created{}, f.err
	}
	f.created = append(f.created, email+"|"+note+"|"+ttl.String())
	return invitation.Created{Token: strings.Repeat("A", 43)}, nil
}

func (f *fakeInviter) List(context.Context) ([]invitation.Invitation, error) { return f.list, f.err }

func (f *fakeInviter) Revoke(_ context.Context, id uuid.UUID) error {
	f.revoked = append(f.revoked, id)
	return f.err
}

func TestInviteCreatePrintsTheLinkOnce(t *testing.T) {
	t.Parallel()

	svc := &fakeInviter{}
	var out bytes.Buffer
	args := []string{"create", "--email", "a@example.org", "--note", "for Anna", "--ttl", "336h"}
	if err := runInvite(t.Context(), svc, "https://app.example.com/", args, &out); err != nil {
		t.Fatalf("runInvite: %v", err)
	}
	if want := "https://app.example.com/invite#" + strings.Repeat("A", 43) + "\n"; out.String() != want {
		t.Errorf("output = %q, want %q", out.String(), want)
	}
	if len(svc.created) != 1 || svc.created[0] != "a@example.org|for Anna|336h0m0s" {
		t.Errorf("created = %v", svc.created)
	}
}

func TestInviteCreateDefaultsToFourteenDays(t *testing.T) {
	t.Parallel()

	svc := &fakeInviter{}
	if err := runInvite(t.Context(), svc, "https://app.example.com", []string{"create", "--email", "a@example.org"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if svc.created[0] != "a@example.org||336h0m0s" {
		t.Errorf("created = %v", svc.created)
	}
}

func TestInviteUsageErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		app    string
		args   []string
		usage  bool
		fakeFn error
	}{
		{"no subcommand", "https://a", nil, true, nil},
		{"unknown subcommand", "https://a", []string{"send"}, true, nil},
		{"create without e-mail", "https://a", []string{"create"}, true, nil},
		{"create with a stray argument", "https://a", []string{"create", "--email", "a@b.de", "extra"}, true, nil},
		{"create with an unknown flag", "https://a", []string{"create", "--email", "a@b.de", "--loud"}, true, nil},
		{"create with a bad ttl", "https://a", []string{"create", "--email", "a@b.de", "--ttl", "soon"}, true, nil},
		{"list with arguments", "https://a", []string{"list", "x"}, true, nil},
		{"revoke without ID", "https://a", []string{"revoke"}, true, nil},
		{"revoke with a bad ID", "https://a", []string{"revoke", "123"}, true, nil},
		{"bad e-mail", "https://a", []string{"create", "--email", "x"}, true, invitation.ErrEmail},
		{"ttl out of range", "https://a", []string{"create", "--email", "a@b.de"}, true, invitation.ErrTTL},
		{"no app URL", "", []string{"create", "--email", "a@b.de"}, false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			err := runInvite(t.Context(), &fakeInviter{err: tt.fakeFn}, tt.app, tt.args, &out)
			if err == nil {
				t.Fatal("runInvite succeeded")
			}
			var usageErr usageError
			if errors.As(err, &usageErr) != tt.usage {
				t.Errorf("error = %v, usage error = %v, want %v", err, errors.As(err, &usageErr), tt.usage)
			}
			if out.Len() != 0 {
				t.Errorf("a failed command printed %q", out.String())
			}
		})
	}
}

func TestInviteListNeverPrintsATokenOrAHash(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	used := time.Now()
	svc := &fakeInviter{list: []invitation.Invitation{
		{ID: id, Email: "a@example.org", Note: "for Anna", ExpiresAt: time.Now().Add(time.Hour)},
		{ID: uuid.New(), Email: "b@example.org", ExpiresAt: time.Now().Add(time.Hour), UsedAt: &used},
		{ID: uuid.New(), Email: "c@example.org", ExpiresAt: time.Now().Add(-time.Hour)},
	}}
	var out bytes.Buffer
	if err := runInvite(t.Context(), svc, "https://app.example.com", []string{"list"}, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ID", "EMAIL", id.String(), "a@example.org", "for Anna", "pending", "used", "expired"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the list does not contain %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "/invite#") {
		t.Errorf("the list prints a link:\n%s", out.String())
	}
}

func TestInviteRevoke(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	svc := &fakeInviter{}
	var out bytes.Buffer
	if err := runInvite(t.Context(), svc, "", []string{"revoke", id.String()}, &out); err != nil {
		t.Fatal(err)
	}
	if len(svc.revoked) != 1 || svc.revoked[0] != id || !strings.Contains(out.String(), id.String()) {
		t.Errorf("revoked = %v, output = %q", svc.revoked, out.String())
	}
	svc.err = invitation.ErrNotFound
	err := runInvite(t.Context(), svc, "", []string{"revoke", id.String()}, &out)
	if err == nil || !strings.Contains(err.Error(), "no invitation") {
		t.Errorf("error = %v", err)
	}
}

func TestDeprecatedWarnings(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&out, nil))
	warnDeprecated(t.Context(), logger, nil)
	if out.Len() != 0 {
		t.Fatal("unexpected warning")
	}
	warnDeprecated(t.Context(), logger, []config.Replacement{{Old: "CALBRIDGE_SIGNIN_OIDC_ISSUER", New: "CALBRIDGE_OIDC_ISSUER"}})
	for _, want := range []string{"WARN", "CALBRIDGE_SIGNIN_OIDC_ISSUER", "CALBRIDGE_OIDC_ISSUER", "1.0.0"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %s", want)
		}
	}
}

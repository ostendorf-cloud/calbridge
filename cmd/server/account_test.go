// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/account"
)

// fakeAccounts records what the command asks for.
type fakeAccounts struct {
	deleted  []uuid.UUID
	exported []uuid.UUID
	err      error
	pending  bool
}

func (f *fakeAccounts) Delete(_ context.Context, id uuid.UUID) (bool, error) {
	f.deleted = append(f.deleted, id)
	return f.pending && f.err == nil, f.err
}

func (f *fakeAccounts) Export(_ context.Context, id uuid.UUID) (account.Export, error) {
	f.exported = append(f.exported, id)
	if f.err != nil {
		return account.Export{}, f.err
	}
	return account.Export{Format: account.ExportFormat, Version: account.ExportVersion, Account: account.ExportAccount{ID: id}}, nil
}

func TestAccountCommand(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	tests := []struct {
		name      string
		args      []string
		err       error
		pending   bool
		wantUsage bool
		wantErr   string
		wantOut   string
		wantCalls int
	}{
		{name: "no subcommand", wantUsage: true},
		{name: "unknown subcommand", args: []string{"frobnicate"}, wantUsage: true},
		{name: "export without ID", args: []string{"export"}, wantUsage: true},
		{name: "export with two IDs", args: []string{"export", id.String(), id.String()}, wantUsage: true},
		{name: "export with a bad ID", args: []string{"export", "nope"}, wantUsage: true},
		{name: "export", args: []string{"export", id.String()}, wantOut: `"format": "calbridge-account-export"`, wantCalls: 1},
		{name: "export of an unknown account", args: []string{"export", id.String()}, err: account.ErrNotFound, wantErr: "no account with this ID", wantCalls: 1},
		{name: "delete without ID", args: []string{"delete"}, wantUsage: true},
		{name: "delete without --yes", args: []string{"delete", id.String()}, wantUsage: true},
		{name: "delete with a bad ID", args: []string{"delete", "nope", "--yes"}, wantUsage: true},
		{name: "delete with an unknown flag", args: []string{"delete", id.String(), "--now"}, wantUsage: true},
		{name: "delete with an extra argument", args: []string{"delete", id.String(), "--yes", "more"}, wantUsage: true},
		{name: "delete of an account with calendar accounts", args: []string{"delete", id.String(), "--yes"}, pending: true, wantOut: "deletion started " + id.String() + ": the server removes the copies and then finishes it\n", wantCalls: 1},
		{name: "delete", args: []string{"delete", id.String(), "--yes"}, wantOut: "deleted " + id.String() + "\n", wantCalls: 1},
		{name: "delete of an unknown account", args: []string{"delete", id.String(), "--yes"}, err: account.ErrNotFound, wantErr: "no account with this ID", wantCalls: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			svc := &fakeAccounts{err: tt.err, pending: tt.pending}
			var out bytes.Buffer
			err := runAccount(t.Context(), svc, tt.args, &out)
			var usage usageError
			if got := errors.As(err, &usage); got != tt.wantUsage {
				t.Errorf("usage error = %v (%v), want %v", got, err, tt.wantUsage)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("error = %v, want one with %q", err, tt.wantErr)
			}
			if !tt.wantUsage && tt.wantErr == "" && err != nil {
				t.Errorf("error = %v", err)
			}
			if !strings.Contains(out.String(), tt.wantOut) {
				t.Errorf("output = %q, want %q in it", out.String(), tt.wantOut)
			}
			if calls := len(svc.deleted) + len(svc.exported); calls != tt.wantCalls {
				t.Errorf("calls = %d, want %d", calls, tt.wantCalls)
			}
		})
	}
}

func TestAccountExportWritesOnlyJSON(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	var out bytes.Buffer
	if err := runAccount(t.Context(), &fakeAccounts{}, []string{"export", id.String()}, &out); err != nil {
		t.Fatal(err)
	}
	var got account.Export
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("the output is not one JSON document: %v\n%s", err, out.String())
	}
	if got.Account.ID != id {
		t.Errorf("account ID = %v, want %v", got.Account.ID, id)
	}
	if !strings.Contains(out.String(), "\n  \"") {
		t.Errorf("the JSON is not indented:\n%s", out.String())
	}
}

func TestRunAccountNeedsTheDatabaseSetting(t *testing.T) {
	t.Setenv("CALBRIDGE_DATABASE_URL", "")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"account", "export", uuid.NewString()}, &stdout, &stderr); code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want nothing: the log goes to stderr", stdout.String())
	}
	if !strings.Contains(stderr.String(), "CALBRIDGE_DATABASE_URL") {
		t.Errorf("stderr = %q", stderr.String())
	}
}

type fakePurger struct {
	calls atomic.Int32
	err   error
}

func (f *fakePurger) PurgeDeleted(context.Context) (int, error) {
	f.calls.Add(1)
	return 3, f.err
}

func TestPurgeLoopRunsAtOnceAndEveryInterval(t *testing.T) {
	t.Parallel()
	second := &fakePurger{}
	svc := &fakePurger{err: errors.New("database is down")}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	var logs bytes.Buffer
	go func() {
		purgeLoop(ctx, slog.New(slog.NewTextHandler(&logs, nil)), []purgeJob{{"first", svc.PurgeDeleted}, {"second", second.PurgeDeleted}}, 5*time.Millisecond)
		close(done)
	}()
	deadline := time.After(5 * time.Second)
	for second.calls.Load() < 3 {
		select {
		case <-deadline:
			t.Fatalf("the loop ran %d times", svc.calls.Load())
		case <-time.After(time.Millisecond):
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the loop did not stop with the context")
	}
}

// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package mcp_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/govue/ratelimit"

	"github.com/ostendorf-cloud/calbridge/internal/mcp"
	"github.com/ostendorf-cloud/calbridge/internal/storage"
	"github.com/ostendorf-cloud/calbridge/internal/storage/storagetest"
)

// rows splits a JSON array into its elements, sorted, so two answers that
// list the same rows in another order compare equal.
func rows(t *testing.T, text string) []string {
	t.Helper()

	var raw []json.RawMessage
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		t.Fatalf("decode a list from %q: %v", text, err)
	}

	out := make([]string, 0, len(raw))
	for _, row := range raw {
		out = append(out, string(row))
	}

	slices.Sort(out)

	return out
}

const listCalls = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`

// failure is the body of a tool failure.
type failure struct {
	Status int    `json:"status"`
	Code   string `json:"code"`
}

func failureOf(t *testing.T, got toolResult) failure {
	t.Helper()

	var f failure
	if err := json.Unmarshal([]byte(got.Text), &f); err != nil {
		t.Fatalf("decode a failure from %q: %v", got.Text, err)
	}

	return f
}

// grantOf stores a grant from owner to grantee and returns it.
func (w *world) grantOf(owner, grantee storage.User, calendar storage.Calendar, level storage.DetailLevel) storage.CalendarGrant {
	w.t.Helper()

	var grant storage.CalendarGrant

	if err := w.store.WithUser(w.t.Context(), owner.ID, func(ctx context.Context) error {
		var err error

		grant, err = w.store.CalendarGrants().Create(ctx, storage.CalendarGrant{
			OwnerUserID: owner.ID, GranteeUserID: grantee.ID, CalendarID: calendar.ID, MaxDetailLevel: level,
		})

		return err
	}); err != nil {
		w.t.Fatalf("seed a grant: %v", err)
	}

	return grant
}

func TestGrantToolsAreRateLimitedPerUser(t *testing.T) {
	// Two grant changes per user, then the budget is empty.
	w := newWorldWith(t, 1000, 2, nil)
	first, _ := w.token(w.owner, storage.APITokenScopeWrite, testNow.Add(time.Hour))
	second, _ := w.token(w.owner, storage.APITokenScopeWrite, testNow.Add(time.Hour))

	create := func(secret, calendarID string) toolResult {
		return w.call(secret, "create_grant", map[string]string{
			"grantee_email": "other@example.com", "calendar_id": calendarID, "max_detail_level": "busy_block",
		})
	}

	if got := create(first, w.ownerWork.ID.String()); got.IsError {
		t.Fatalf("the first create_grant: %s", got.Text)
	}

	if got := create(first, w.ownerHome.ID.String()); got.IsError {
		t.Fatalf("the second create_grant: %s", got.Text)
	}

	spent := len(w.store.AuditEntries())

	t.Run("the third call is refused", func(t *testing.T) {
		got := create(first, w.ownerWork.ID.String())
		if !got.IsError {
			t.Fatalf("a call over the budget answers %+v, want a refusal", got)
		}

		if f := failureOf(t, got); f.Status != http.StatusTooManyRequests || f.Code != "too_many_requests" {
			t.Errorf("refusal = %+v, want 429 too_many_requests", f)
		}
	})

	t.Run("a second token of the same user shares the budget", func(t *testing.T) {
		if got := create(second, w.ownerWork.ID.String()); !got.IsError {
			t.Fatalf("a new token bought more calls: %+v", got)
		}
	})

	t.Run("update_grant draws on the same budget", func(t *testing.T) {
		// The budget is spent before the id is looked at.
		got := w.call(first, "update_grant", map[string]string{
			"grant_id": uuid.NewString(), "max_detail_level": "busy_block",
		})
		if f := failureOf(t, got); !got.IsError || f.Status != http.StatusTooManyRequests {
			t.Fatalf("update_grant answers %+v, want 429", got)
		}
	})

	t.Run("a refused call changes and records nothing", func(t *testing.T) {
		if got := len(w.store.AuditEntries()); got != spent {
			t.Errorf("audit entries = %d, want %d: a refused call left a row", got, spent)
		}
	})

	t.Run("reads and edge changes are not limited", func(t *testing.T) {
		if got := w.call(first, "list_grants", map[string]string{}); got.IsError {
			t.Errorf("list_grants: %s", got.Text)
		}

		if got := w.call(first, "create_edge", map[string]string{
			"source_calendar_id": w.ownerWork.ID.String(),
			"target_calendar_id": w.ownerHome.ID.String(),
			"detail_level":       "full",
		}); got.IsError {
			t.Errorf("create_edge: %s", got.Text)
		}
	})

	t.Run("another user keeps a full budget", func(t *testing.T) {
		secret, _ := w.token(w.other, storage.APITokenScopeWrite, testNow.Add(time.Hour))

		got := w.call(secret, "create_grant", map[string]string{
			"grantee_email": "owner@example.com", "calendar_id": w.otherCal.ID.String(), "max_detail_level": "busy_block",
		})
		if got.IsError {
			t.Errorf("create_grant by another user: %s", got.Text)
		}
	})
}

func TestAReadTokenSpendsNoGrantBudget(t *testing.T) {
	w := newWorldWith(t, 1000, 1, nil)
	read, _ := w.token(w.owner, storage.APITokenScopeRead, testNow.Add(time.Hour))
	write, _ := w.token(w.owner, storage.APITokenScopeWrite, testNow.Add(time.Hour))

	for range 3 {
		got := w.call(read, "create_grant", map[string]string{
			"grantee_email": "other@example.com", "calendar_id": w.ownerWork.ID.String(), "max_detail_level": "busy_block",
		})
		if f := failureOf(t, got); f.Status != http.StatusForbidden {
			t.Fatalf("a read token answers %+v, want 403", f)
		}
	}

	got := w.call(write, "create_grant", map[string]string{
		"grantee_email": "other@example.com", "calendar_id": w.ownerWork.ID.String(), "max_detail_level": "busy_block",
	})
	if got.IsError {
		t.Errorf("a write token after refused read calls: %s", got.Text)
	}
}

// TestNoToolChangesAConnection proves the surface cannot reach a connection,
// not only that the tool list leaves one out: a call by the name of a
// connection change is refused at the protocol level, and the connections
// of the user are the same afterwards.
func TestNoToolChangesAConnection(t *testing.T) {
	w := newWorld(t, 1000)
	secret, _ := w.token(w.owner, storage.APITokenScopeWrite, testNow.Add(time.Hour))

	before := w.call(secret, "list_connections", map[string]string{})
	if before.IsError {
		t.Fatalf("list_connections: %s", before.Text)
	}

	names := []string{
		"create_connection", "update_connection", "delete_connection", "connect", "disconnect",
		"create_account", "delete_account", "update_connection_credentials",
	}

	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			got := w.post(secret, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"`+name+
				`","arguments":{"provider":"google","display_name":"x"}}}`)

			if got.status != http.StatusOK || !strings.Contains(got.body, `"code":-32602`) ||
				!strings.Contains(got.body, "unknown tool") {
				t.Errorf("a call to %s answers %d %s, want -32602 unknown tool", name, got.status, got.body)
			}
		})
	}

	after := w.call(secret, "list_connections", map[string]string{})
	if got, want := rows(t, after.Text), rows(t, before.Text); len(want) != 2 || !slices.Equal(got, want) {
		t.Errorf("the connections changed: before %s, after %s", before.Text, after.Text)
	}

	if entries := w.store.AuditEntries(); len(entries) != 0 {
		t.Errorf("audit entries = %d, want none: a refused call left a row", len(entries))
	}
}

func TestOriginRule(t *testing.T) {
	w := newWorldWith(t, 1000, 1000, []string{"https://claude.ai", "http://localhost:6274/"})
	secret, _ := w.token(w.owner, storage.APITokenScopeRead, testNow.Add(time.Hour))

	cases := []struct {
		name   string
		origin []string
		want   int
	}{
		{"no Origin header", nil, http.StatusOK},
		{"a listed origin", []string{"https://claude.ai"}, http.StatusOK},
		{"a listed origin in other case", []string{"HTTPS://Claude.AI"}, http.StatusOK},
		{"a listed origin with a port", []string{"http://localhost:6274"}, http.StatusOK},
		{"an unlisted origin", []string{"https://evil.example"}, http.StatusForbidden},
		{"the same host on another scheme", []string{"http://claude.ai"}, http.StatusForbidden},
		{"the same host on another port", []string{"https://claude.ai:8443"}, http.StatusForbidden},
		{"a subdomain of a listed origin", []string{"https://app.claude.ai"}, http.StatusForbidden},
		{"the null origin", []string{"null"}, http.StatusForbidden},
		{"an empty Origin header", []string{""}, http.StatusForbidden},
		{"a value that is not an origin", []string{"https://claude.ai/path"}, http.StatusForbidden},
		{"a listed origin next to an unlisted one", []string{"https://claude.ai", "https://evil.example"}, http.StatusForbidden},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := w.postWithOrigins(secret, listCalls, c.origin)
			if got.status != c.want {
				t.Errorf("status = %d, want %d, body %s", got.status, c.want, got.body)
			}
		})
	}

	t.Run("a refused origin is refused before the token check", func(t *testing.T) {
		got := w.postWithOrigins("", listCalls, []string{"https://evil.example"})
		if got.status != http.StatusForbidden {
			t.Errorf("status = %d, want 403, not the 401 of a missing token", got.status)
		}

		if got.header.Get("WWW-Authenticate") != "" {
			t.Error("a refused origin answered with a token challenge")
		}
	})
}

func TestNewServerNeedsAGrantLimitAndValidOrigins(t *testing.T) {
	base := func() mcp.Options {
		return mcp.Options{
			Store:          storagetest.NewStore(),
			Logger:         slog.New(slog.DiscardHandler),
			FailedAttempts: ratelimit.New(1, time.Hour, 10),
			GrantChanges:   ratelimit.New(1, time.Hour, 10),
		}
	}

	if _, err := mcp.NewServer(base()); err != nil {
		t.Fatalf("NewServer() error = %v", err)
	}

	noLimit := base()
	noLimit.GrantChanges = nil

	if _, err := mcp.NewServer(noLimit); err == nil {
		t.Error("NewServer() accepted a server with no grant change limit")
	}

	badOrigin := base()
	badOrigin.AllowedOrigins = []string{"https://claude.ai/path"}

	if _, err := mcp.NewServer(badOrigin); err == nil {
		t.Error("NewServer() accepted an allowed origin with a path")
	}
}

func TestNoAllowedOriginsRefusesEveryBrowserOrigin(t *testing.T) {
	w := newWorld(t, 1000)
	secret, _ := w.token(w.owner, storage.APITokenScopeRead, testNow.Add(time.Hour))

	if got := w.postWithOrigins(secret, listCalls, []string{"https://claude.ai"}); got.status != http.StatusForbidden {
		t.Errorf("with an empty list an origin answers %d, want 403", got.status)
	}

	if got := w.postWithOrigins(secret, listCalls, nil); got.status != http.StatusOK {
		t.Errorf("with no Origin header the answer is %d, want 200", got.status)
	}
}

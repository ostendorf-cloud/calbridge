// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package mcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/govue/ratelimit"

	"github.com/ostendorf-cloud/calbridge/internal/apitoken"
	"github.com/ostendorf-cloud/calbridge/internal/mcp"
	"github.com/ostendorf-cloud/calbridge/internal/storage"
	"github.com/ostendorf-cloud/calbridge/internal/storage/storagetest"
)

var testNow = time.Date(2026, time.November, 28, 12, 0, 0, 0, time.UTC)

// The in-memory store keeps its user scope in one field, so tests that
// share a store with a running server must not run in parallel. See
// internal/httpapi's serial helper for the full reason.

type world struct {
	t      *testing.T
	store  *storagetest.Store
	server *httptest.Server
	logs   *bytes.Buffer

	owner, other storage.User
	// Calendars: ownerWork and ownerHome belong to owner, otherCal to other.
	ownerWork, ownerHome, otherCal storage.Calendar
}

func newWorld(t *testing.T, burst int) *world {
	t.Helper()

	return newWorldWith(t, burst, 1000, nil)
}

// newWorldWith sets the grant change budget and the allowed origins too.
func newWorldWith(t *testing.T, burst, grantBurst int, origins []string) *world {
	t.Helper()

	store := storagetest.NewStore()
	logs := &bytes.Buffer{}

	server, err := mcp.NewServer(mcp.Options{
		Store:          store,
		Logger:         slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Now:            func() time.Time { return testNow },
		FailedAttempts: ratelimit.New(burst, time.Hour, 1000),
		GrantChanges:   ratelimit.New(grantBurst, time.Hour, 1000),
		AllowedOrigins: origins,
	})
	if err != nil {
		t.Fatalf("NewServer() error = %v", err)
	}

	httpServer := httptest.NewServer(server.Handler())
	t.Cleanup(httpServer.Close)

	w := &world{t: t, store: store, server: httpServer, logs: logs}
	w.owner = w.user("owner@example.com")
	w.other = w.user("other@example.com")
	w.ownerWork = w.calendar(w.owner, "Work")
	w.ownerHome = w.calendar(w.owner, "Home")
	w.otherCal = w.calendar(w.other, "Private")

	return w
}

func (w *world) user(email string) storage.User {
	w.t.Helper()

	user, err := w.store.Users().Create(w.t.Context(), storage.User{Email: email, Status: storage.UserStatusActive})
	if err != nil {
		w.t.Fatalf("create %s: %v", email, err)
	}

	return user
}

func (w *world) calendar(user storage.User, name string) storage.Calendar {
	w.t.Helper()

	var calendar storage.Calendar

	if err := w.store.WithUser(w.t.Context(), user.ID, func(ctx context.Context) error {
		connection, err := w.store.Connections().Create(ctx, storage.Connection{
			UserID: user.ID, Provider: storage.ConnectionProviderGoogle,
			DisplayName: name + " account", Credentials: []byte("not-a-real-refresh-token"),
		})
		if err != nil {
			return err
		}

		calendar, err = w.store.Calendars().Create(ctx, storage.Calendar{
			UserID: user.ID, ConnectionID: connection.ID, ExternalID: name + "@example.com", Name: name,
		})

		return err
	}); err != nil {
		w.t.Fatalf("seed calendar %s: %v", name, err)
	}

	return calendar
}

// token stores a token for user and returns its secret and row.
func (w *world) token(user storage.User, scope storage.APITokenScope, expires time.Time) (string, storage.APIToken) {
	w.t.Helper()

	secret, hash, err := apitoken.Generate()
	if err != nil {
		w.t.Fatalf("generate a token: %v", err)
	}

	var stored storage.APIToken

	if err := w.store.WithUser(w.t.Context(), user.ID, func(ctx context.Context) error {
		var err error

		stored, err = w.store.APITokens().Create(ctx, storage.APIToken{
			UserID: user.ID, Name: "test", Scope: scope, ExpiresAt: expires,
		}, hash)

		return err
	}); err != nil {
		w.t.Fatalf("store a token: %v", err)
	}

	return secret, stored
}

type answer struct {
	status int
	header http.Header
	body   string
}

func (w *world) post(bearer, body string) answer {
	w.t.Helper()

	return w.postWithOrigins(bearer, body, nil)
}

// postWithOrigins sends one Origin header line for each value, an empty
// value included.
func (w *world) postWithOrigins(bearer, body string, origins []string) answer {
	w.t.Helper()

	req, err := http.NewRequestWithContext(w.t.Context(), http.MethodPost, w.server.URL+mcp.Path, strings.NewReader(body))
	if err != nil {
		w.t.Fatalf("build the request: %v", err)
	}

	req.Header.Set("Content-Type", "application/json")

	for _, origin := range origins {
		req.Header.Add("Origin", origin)
	}

	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		w.t.Fatalf("post: %v", err)
	}

	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		w.t.Fatalf("read the answer: %v", err)
	}

	return answer{status: resp.StatusCode, header: resp.Header, body: string(raw)}
}

type toolResult struct {
	IsError bool
	Text    string
}

// call posts a tools/call and returns the tool's result.
func (w *world) call(secret, name string, args any) toolResult {
	w.t.Helper()

	encoded, err := json.Marshal(args)
	if err != nil {
		w.t.Fatalf("encode arguments: %v", err)
	}

	got := w.post(secret, fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, name, encoded))
	if got.status != http.StatusOK {
		w.t.Fatalf("tools/call %s: status = %d, body %s", name, got.status, got.body)
	}

	var envelope struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
		Error *struct{ Message string } `json:"error"`
	}

	if err := json.Unmarshal([]byte(got.body), &envelope); err != nil {
		w.t.Fatalf("decode %s: %v", got.body, err)
	}

	if envelope.Error != nil || len(envelope.Result.Content) != 1 {
		w.t.Fatalf("tools/call %s: no result in %s", name, got.body)
	}

	return toolResult{IsError: envelope.Result.IsError, Text: envelope.Result.Content[0].Text}
}

func (w *world) toolNames(secret string) []string {
	w.t.Helper()

	got := w.post(secret, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)

	var envelope struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}

	if err := json.Unmarshal([]byte(got.body), &envelope); err != nil {
		w.t.Fatalf("decode %s: %v", got.body, err)
	}

	names := make([]string, 0, len(envelope.Result.Tools))
	for _, tool := range envelope.Result.Tools {
		names = append(names, tool.Name)
	}

	return names
}

func TestAnUnusableTokenGetsOneAnswer(t *testing.T) {
	w := newWorld(t, 1000)

	revokedSecret, revoked := w.token(w.owner, storage.APITokenScopeWrite, testNow.Add(time.Hour))
	if err := w.store.WithUser(t.Context(), w.owner.ID, func(ctx context.Context) error {
		_, err := w.store.APITokens().Revoke(ctx, revoked.ID, testNow)

		return err
	}); err != nil {
		t.Fatalf("revoke: %v", err)
	}

	expiredSecret, _ := w.token(w.owner, storage.APITokenScopeWrite, testNow.Add(-time.Second))
	unknownSecret, _, err := apitoken.Generate()
	if err != nil {
		t.Fatalf("generate: %v", err)
	}

	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`

	cases := map[string]string{
		"no header":    "",
		"malformed":    "cbt_short",
		"unknown":      unknownSecret,
		"revoked":      revokedSecret,
		"expired":      expiredSecret,
		"wrong prefix": "xyz_" + unknownSecret[len(apitoken.Prefix):],
	}

	var first *answer

	for _, name := range []string{"no header", "malformed", "unknown", "revoked", "expired", "wrong prefix"} {
		got := w.post(cases[name], ping)

		if got.status != http.StatusUnauthorized {
			t.Fatalf("%s: status = %d, want %d", name, got.status, http.StatusUnauthorized)
		}

		if first == nil {
			first = &got

			continue
		}

		if got.body != first.body || got.header.Get("WWW-Authenticate") != first.header.Get("WWW-Authenticate") ||
			got.header.Get("Content-Type") != first.header.Get("Content-Type") {
			t.Errorf("%s answers %+v, want the answer of the first case %+v", name, got, *first)
		}
	}
}

func TestFailedAttemptsAreLimitedPerClientAddress(t *testing.T) {
	w := newWorld(t, 3)

	secret, _ := w.token(w.owner, storage.APITokenScopeRead, testNow.Add(time.Hour))

	for i := range 3 {
		if got := w.post("cbt_wrong", `{}`); got.status != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status = %d, want %d", i, got.status, http.StatusUnauthorized)
		}
	}

	got := w.post("cbt_wrong", `{}`)
	if got.status != http.StatusTooManyRequests || got.header.Get("Retry-After") == "" {
		t.Fatalf("attempt 4: status = %d, Retry-After = %q, want a 429 with Retry-After",
			got.status, got.header.Get("Retry-After"))
	}

	// A valid token is not charged, so a person is not locked out by an
	// address that guesses.
	if got := w.post(secret, `{"jsonrpc":"2.0","id":1,"method":"ping"}`); got.status != http.StatusOK {
		t.Errorf("a valid token after the limit: status = %d, want %d", got.status, http.StatusOK)
	}
}

func TestTheProtocolSurface(t *testing.T) {
	w := newWorld(t, 1000)
	secret, _ := w.token(w.owner, storage.APITokenScopeWrite, testNow.Add(time.Hour))

	t.Run("GET is refused", func(t *testing.T) {
		resp, err := http.Get(w.server.URL + mcp.Path) //nolint:noctx // a plain request in a test
		if err != nil {
			t.Fatalf("get: %v", err)
		}

		_ = resp.Body.Close()

		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusMethodNotAllowed)
		}
	})

	t.Run("initialize negotiates a known version", func(t *testing.T) {
		got := w.post(secret, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
		if !strings.Contains(got.body, `"protocolVersion":"2025-03-26"`) || !strings.Contains(got.body, `"tools"`) {
			t.Errorf("body = %s", got.body)
		}
	})

	t.Run("a notification gets 202 and no body", func(t *testing.T) {
		got := w.post(secret, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
		if got.status != http.StatusAccepted || got.body != "" {
			t.Errorf("status = %d, body = %q, want 202 and empty", got.status, got.body)
		}
	})

	t.Run("a batch is refused", func(t *testing.T) {
		got := w.post(secret, `[{"jsonrpc":"2.0","id":1,"method":"ping"}]`)
		if !strings.Contains(got.body, "-32600") {
			t.Errorf("body = %s, want an invalid request error", got.body)
		}
	})

	t.Run("an unknown method and an unknown tool", func(t *testing.T) {
		if got := w.post(secret, `{"jsonrpc":"2.0","id":1,"method":"resources/list"}`); !strings.Contains(got.body, "-32601") {
			t.Errorf("method: body = %s", got.body)
		}

		if got := w.post(secret, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"delete_edge"}}`); !strings.Contains(got.body, "-32602") {
			t.Errorf("tool: body = %s", got.body)
		}
	})

	t.Run("not json", func(t *testing.T) {
		if got := w.post(secret, `nope`); !strings.Contains(got.body, "-32700") {
			t.Errorf("body = %s, want a parse error", got.body)
		}
	})
}

func TestTheToolSurfaceHasNoDeleteNoEventAndNoConnectionTool(t *testing.T) {
	w := newWorld(t, 1000)
	secret, _ := w.token(w.owner, storage.APITokenScopeWrite, testNow.Add(time.Hour))

	want := []string{
		"list_topology", "list_connections", "list_calendars", "list_edges", "list_grants",
		"create_edge", "update_edge", "create_grant", "update_grant",
	}

	if got := w.toolNames(secret); !slices.Equal(got, want) {
		t.Fatalf("tools = %v, want %v", got, want)
	}

	if got := mcp.ToolNames(); !slices.Equal(got, want) {
		t.Errorf("ToolNames() = %v, want %v", got, want)
	}

	for _, forbidden := range []string{"delete", "event", "create_connection", "connect", "delete_grant", "delete_edge"} {
		for _, name := range want {
			if name == forbidden {
				t.Errorf("tool %q must not exist", name)
			}
		}
	}

	read, _ := w.token(w.owner, storage.APITokenScopeRead, testNow.Add(time.Hour))
	if got := w.toolNames(read); !slices.Equal(got, want[:5]) {
		t.Errorf("a read token lists %v, want %v", got, want[:5])
	}
}

func TestAReadTokenCannotChangeAnything(t *testing.T) {
	w := newWorld(t, 1000)
	read, _ := w.token(w.owner, storage.APITokenScopeRead, testNow.Add(time.Hour))

	got := w.call(read, "create_edge", map[string]string{
		"source_calendar_id": w.ownerWork.ID.String(),
		"target_calendar_id": w.ownerHome.ID.String(),
		"detail_level":       "full",
	})

	if !got.IsError || !strings.Contains(got.Text, "permission_denied") {
		t.Fatalf("result = %+v, want a permission_denied refusal", got)
	}

	if edges := w.call(read, "list_edges", map[string]string{}); strings.Contains(edges.Text, w.ownerWork.ID.String()) {
		t.Errorf("an edge exists after a refused create: %s", edges.Text)
	}

	if entries := w.store.AuditEntries(); len(entries) != 0 {
		t.Errorf("audit entries = %d, want none for a refused call", len(entries))
	}
}

// TestAMissingRowAndARowOfSomeoneElseAreOneAnswer is the property the tools
// are held to hardest: the bytes a client reads must not tell it whether an
// id exists under another account.
func TestAMissingRowAndARowOfSomeoneElseAreOneAnswer(t *testing.T) {
	w := newWorld(t, 1000)
	secret, _ := w.token(w.owner, storage.APITokenScopeWrite, testNow.Add(time.Hour))

	// An edge of the other account.
	otherHome := w.calendar(w.other, "Other Home")

	var otherEdge storage.Edge

	if err := w.store.WithUser(t.Context(), w.other.ID, func(ctx context.Context) error {
		var err error

		otherEdge, err = w.store.Edges().Create(ctx, storage.Edge{
			UserID: w.other.ID, SourceCalendarID: w.otherCal.ID, TargetCalendarID: otherHome.ID,
			DetailLevel: storage.DetailLevelFull,
		})

		return err
	}); err != nil {
		t.Fatalf("seed the other edge: %v", err)
	}

	missing := uuid.NewString()

	cases := []struct {
		name string
		tool string
		args func(id string) map[string]string
		// foreign is the id of a row under the other account.
		foreign string
	}{
		{"source calendar", "create_edge", func(id string) map[string]string {
			return map[string]string{
				"source_calendar_id": id, "target_calendar_id": w.ownerHome.ID.String(), "detail_level": "busy_block",
			}
		}, w.otherCal.ID.String()},
		{"target calendar", "create_edge", func(id string) map[string]string {
			return map[string]string{
				"source_calendar_id": w.ownerWork.ID.String(), "target_calendar_id": id, "detail_level": "busy_block",
			}
		}, w.otherCal.ID.String()},
		{"edge", "update_edge", func(id string) map[string]string {
			return map[string]string{"edge_id": id, "detail_level": "busy_block"}
		}, otherEdge.ID.String()},
		{"grant calendar", "create_grant", func(id string) map[string]string {
			return map[string]string{
				"grantee_email": "other@example.com", "calendar_id": id, "max_detail_level": "busy_block",
			}
		}, w.otherCal.ID.String()},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			hidden := w.call(secret, c.tool, c.args(c.foreign))
			never := w.call(secret, c.tool, c.args(missing))

			if !hidden.IsError || hidden != never {
				t.Fatalf("a hidden id answers %+v, a missing id answers %+v, want one error answer", hidden, never)
			}

			if !strings.Contains(hidden.Text, `"status":404`) {
				t.Errorf("answer = %s, want a 404 refusal", hidden.Text)
			}

			if strings.Contains(hidden.Text, c.foreign) || strings.Contains(hidden.Text, missing) {
				t.Errorf("the answer repeats an id: %s", hidden.Text)
			}
		})
	}

	if entries := w.store.AuditEntries(); len(entries) != 0 {
		t.Errorf("audit entries = %d, want none for refused calls", len(entries))
	}
}

func TestReadToolsShowOnlyTheTokenOwnersRows(t *testing.T) {
	w := newWorld(t, 1000)
	secret, _ := w.token(w.owner, storage.APITokenScopeRead, testNow.Add(time.Hour))

	for _, name := range []string{"list_topology", "list_calendars", "list_connections"} {
		got := w.call(secret, name, map[string]string{})
		if got.IsError {
			t.Fatalf("%s: %s", name, got.Text)
		}

		if strings.Contains(got.Text, w.otherCal.ID.String()) || strings.Contains(got.Text, "Private") {
			t.Errorf("%s shows the other account's calendar: %s", name, got.Text)
		}
	}

	calendars := w.call(secret, "list_calendars", map[string]string{})
	if !strings.Contains(calendars.Text, w.ownerWork.ID.String()) {
		t.Errorf("list_calendars misses the owner's calendar: %s", calendars.Text)
	}

	connections := w.call(secret, "list_connections", map[string]string{})
	if strings.Contains(connections.Text, "refresh-token") || strings.Contains(strings.ToLower(connections.Text), "credential") {
		t.Errorf("list_connections carries a credential: %s", connections.Text)
	}

	if got := w.call(secret, "list_edges", map[string]string{"unexpected": "x"}); !got.IsError {
		t.Error("an unknown argument was accepted")
	}
}

func TestAnAgentCannotExceedAGrant(t *testing.T) {
	w := newWorld(t, 1000)
	secret, _ := w.token(w.owner, storage.APITokenScopeWrite, testNow.Add(time.Hour))

	if err := w.store.WithUser(t.Context(), w.other.ID, func(ctx context.Context) error {
		_, err := w.store.CalendarGrants().Create(ctx, storage.CalendarGrant{
			OwnerUserID: w.other.ID, GranteeUserID: w.owner.ID, CalendarID: w.otherCal.ID,
			MaxDetailLevel: storage.DetailLevelBusyBlock,
		})

		return err
	}); err != nil {
		t.Fatalf("seed the grant: %v", err)
	}

	args := func(level string) map[string]string {
		return map[string]string{
			"source_calendar_id": w.otherCal.ID.String(),
			"target_calendar_id": w.ownerWork.ID.String(),
			"detail_level":       level,
		}
	}

	for _, level := range []string{"full", "title_time"} {
		got := w.call(secret, "create_edge", args(level))
		if !got.IsError || !strings.Contains(got.Text, "permission_denied") {
			t.Errorf("an edge at %s answers %+v, want permission_denied", level, got)
		}
	}

	if got := w.call(secret, "create_edge", args("busy_block")); got.IsError {
		t.Fatalf("an edge inside the grant: %s", got.Text)
	}
}

func TestEveryChangeLeavesAnAuditRowNamingTheToken(t *testing.T) {
	w := newWorld(t, 1000)
	secret, token := w.token(w.owner, storage.APITokenScopeWrite, testNow.Add(time.Hour))

	created := w.call(secret, "create_edge", map[string]string{
		"source_calendar_id": w.ownerWork.ID.String(),
		"target_calendar_id": w.ownerHome.ID.String(),
		"detail_level":       "full",
	})
	if created.IsError {
		t.Fatalf("create_edge: %s", created.Text)
	}

	var edge struct {
		ID string `json:"id"`
	}

	if err := json.Unmarshal([]byte(created.Text), &edge); err != nil {
		t.Fatalf("decode the edge: %v", err)
	}

	if got := w.call(secret, "update_edge", map[string]string{"edge_id": edge.ID, "detail_level": "busy_block"}); got.IsError {
		t.Fatalf("update_edge: %s", got.Text)
	}

	madeGrant := w.call(secret, "create_grant", map[string]string{
		"grantee_email": "other@example.com", "calendar_id": w.ownerWork.ID.String(), "max_detail_level": "title_time",
	})
	if madeGrant.IsError {
		t.Fatalf("create_grant: %s", madeGrant.Text)
	}

	var grant struct {
		ID string `json:"id"`
	}

	if err := json.Unmarshal([]byte(madeGrant.Text), &grant); err != nil {
		t.Fatalf("decode the grant: %v", err)
	}

	if got := w.call(secret, "update_grant", map[string]string{
		"grant_id": grant.ID, "max_detail_level": "busy_block",
	}); got.IsError {
		t.Fatalf("update_grant: %s", got.Text)
	}

	entries := w.store.AuditEntries()

	wantActions := []storage.MCPAuditAction{
		storage.MCPAuditActionCreateEdge, storage.MCPAuditActionUpdateEdge,
		storage.MCPAuditActionCreateGrant, storage.MCPAuditActionUpdateGrant,
	}

	if len(entries) != len(wantActions) {
		t.Fatalf("audit entries = %d, want %d", len(entries), len(wantActions))
	}

	for i, entry := range entries {
		if entry.Action != wantActions[i] || entry.TokenID != token.ID || entry.UserID != w.owner.ID {
			t.Errorf("entry %d = %+v, want action %s by token %s of the owner", i, entry, wantActions[i], token.ID)
		}
	}

	if entries[0].SubjectID.String() != edge.ID || entries[1].SubjectID.String() != edge.ID {
		t.Errorf("edge entries name %s and %s, want the edge %s", entries[0].SubjectID, entries[1].SubjectID, edge.ID)
	}

	if entries[2].SubjectID.String() != grant.ID || entries[3].SubjectID.String() != grant.ID {
		t.Errorf("grant entries name %s and %s, want the grant %s", entries[2].SubjectID, entries[3].SubjectID, grant.ID)
	}
}

func TestUpdateGrant(t *testing.T) {
	w := newWorld(t, 1000)
	secret, _ := w.token(w.owner, storage.APITokenScopeWrite, testNow.Add(time.Hour))
	grant := w.grantOf(w.owner, w.other, w.ownerWork, storage.DetailLevelFull)

	t.Run("the owner narrows a grant", func(t *testing.T) {
		got := w.call(secret, "update_grant", map[string]string{
			"grant_id": grant.ID.String(), "max_detail_level": "busy_block",
		})
		if got.IsError || !strings.Contains(got.Text, `"max_detail_level":"busy_block"`) {
			t.Fatalf("update_grant answers %+v, want the grant at busy_block", got)
		}

		listed := w.call(secret, "list_grants", map[string]string{})
		if !strings.Contains(listed.Text, `"max_detail_level":"busy_block"`) || strings.Contains(listed.Text, `"max_detail_level":"full"`) {
			t.Errorf("list_grants after the change: %s", listed.Text)
		}
	})

	t.Run("the owner widens it again", func(t *testing.T) {
		if got := w.call(secret, "update_grant", map[string]string{
			"grant_id": grant.ID.String(), "max_detail_level": "title_time",
		}); got.IsError {
			t.Fatalf("update_grant: %s", got.Text)
		}
	})

	t.Run("a level that is not one is refused", func(t *testing.T) {
		got := w.call(secret, "update_grant", map[string]string{"grant_id": grant.ID.String(), "max_detail_level": "everything"})
		if f := failureOf(t, got); !got.IsError || f.Status != http.StatusBadRequest {
			t.Errorf("answer = %+v, want 400", got)
		}
	})

	t.Run("a grant id that is not an id answers like a missing grant", func(t *testing.T) {
		malformed := w.call(secret, "update_grant", map[string]string{"grant_id": "nope", "max_detail_level": "full"})
		missing := w.call(secret, "update_grant", map[string]string{"grant_id": uuid.NewString(), "max_detail_level": "full"})

		if !malformed.IsError || malformed != missing {
			t.Errorf("a malformed id answers %+v, a missing one %+v, want one answer", malformed, missing)
		}
	})

	t.Run("an unknown argument is refused", func(t *testing.T) {
		got := w.call(secret, "update_grant", map[string]string{
			"grant_id": grant.ID.String(), "max_detail_level": "full", "grantee_email": "x@example.com",
		})
		if !got.IsError {
			t.Error("an unknown argument was accepted")
		}
	})

	t.Run("the grantee may not change it", func(t *testing.T) {
		granteeSecret, _ := w.token(w.other, storage.APITokenScopeWrite, testNow.Add(time.Hour))

		got := w.call(granteeSecret, "update_grant", map[string]string{
			"grant_id": grant.ID.String(), "max_detail_level": "full",
		})
		if f := failureOf(t, got); !got.IsError || f.Status != http.StatusForbidden {
			t.Errorf("answer = %+v, want 403", got)
		}
	})

	t.Run("a stranger and a missing grant get one answer", func(t *testing.T) {
		third := w.user("third@example.com")
		thirdSecret, _ := w.token(third, storage.APITokenScopeWrite, testNow.Add(time.Hour))

		foreign := w.call(thirdSecret, "update_grant", map[string]string{
			"grant_id": grant.ID.String(), "max_detail_level": "full",
		})
		missing := w.call(thirdSecret, "update_grant", map[string]string{
			"grant_id": uuid.NewString(), "max_detail_level": "full",
		})

		if !foreign.IsError || foreign != missing {
			t.Errorf("a foreign grant answers %+v, a missing one %+v, want one answer", foreign, missing)
		}

		if f := failureOf(t, foreign); f.Status != http.StatusNotFound {
			t.Errorf("status = %d, want 404", f.Status)
		}
	})

	t.Run("a read token is refused", func(t *testing.T) {
		read, _ := w.token(w.owner, storage.APITokenScopeRead, testNow.Add(time.Hour))

		got := w.call(read, "update_grant", map[string]string{"grant_id": grant.ID.String(), "max_detail_level": "full"})
		if !got.IsError || !strings.Contains(got.Text, "permission_denied") {
			t.Errorf("answer = %+v, want permission_denied", got)
		}
	})

	t.Run("only the two changes by the owner left a row", func(t *testing.T) {
		var updates int

		for _, entry := range w.store.AuditEntries() {
			if entry.Action == storage.MCPAuditActionUpdateGrant {
				updates++
			}
		}

		if updates != 2 {
			t.Errorf("update_grant audit rows = %d, want 2", updates)
		}
	})
}

func TestNoSecretReachesTheLog(t *testing.T) {
	w := newWorld(t, 1000)
	secret, _ := w.token(w.owner, storage.APITokenScopeWrite, testNow.Add(time.Hour))

	w.call(secret, "list_topology", map[string]string{})
	w.call(secret, "create_edge", map[string]string{
		"source_calendar_id": w.ownerWork.ID.String(), "target_calendar_id": uuid.NewString(), "detail_level": "full",
	})
	w.post(secret+"x", `{}`)

	if strings.Contains(w.logs.String(), secret) || strings.Contains(w.logs.String(), strings.TrimPrefix(secret, apitoken.Prefix)) {
		t.Fatal("the log holds a token secret")
	}
}

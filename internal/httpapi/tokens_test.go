// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package httpapi_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/apitoken"
	"github.com/ostendorf-cloud/calbridge/internal/storage"
)

type mintedBody struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Scope     string     `json:"scope"`
	ExpiresAt time.Time  `json:"expires_at"`
	RevokedAt *time.Time `json:"revoked_at"`
	Secret    string     `json:"secret"`
}

type tokenListBody struct {
	Tokens []mintedBody `json:"tokens"`
}

func mintBody(name, scope string, days int) string {
	return fmt.Sprintf(`{"name":%q,"scope":%q,"expires_in_days":%d}`, name, scope, days)
}

func mint(t *testing.T, session *testSession, baseURL, body string) (*http.Response, mintedBody) {
	t.Helper()

	resp := do(t, session.client, http.MethodPost, baseURL+"/api/v1/tokens", body, session.csrf)

	var minted mintedBody
	if resp.StatusCode == http.StatusCreated {
		if err := json.NewDecoder(resp.Body).Decode(&minted); err != nil {
			t.Fatalf("decode the minted token: %v", err)
		}
	}

	return resp, minted
}

func listTokens(t *testing.T, session *testSession, baseURL string) (tokenListBody, []byte) {
	t.Helper()

	resp := do(t, session.client, http.MethodGet, baseURL+"/api/v1/tokens", "", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list tokens: status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var raw bytes.Buffer
	if _, err := raw.ReadFrom(resp.Body); err != nil {
		t.Fatalf("read the token list: %v", err)
	}

	var list tokenListBody
	if err := json.Unmarshal(raw.Bytes(), &list); err != nil {
		t.Fatalf("decode the token list: %v", err)
	}

	return list, raw.Bytes()
}

func TestMintingATokenAnswersTheSecretOnceAndStoresOnlyItsHash(t *testing.T) {
	serial(t)

	store, baseURL := graphHandlers(t)
	owner := signIn(t, store, baseURL, testEmail)

	resp, minted := mint(t, owner, baseURL, mintBody("Claude desktop", "write", 30))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("mint status = %d, want %d", resp.StatusCode, http.StatusCreated)
	}

	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}

	if !strings.HasPrefix(minted.Secret, apitoken.Prefix) {
		t.Fatalf("the secret does not start with %q", apitoken.Prefix)
	}

	if want := testNow.Add(30 * 24 * time.Hour); !minted.ExpiresAt.Equal(want) {
		t.Errorf("expires_at = %v, want %v", minted.ExpiresAt, want)
	}

	stored, err := store.APITokens().FindByHash(t.Context(), apitoken.Hash(minted.Secret))
	if err != nil {
		t.Fatalf("find the token by the hash of its secret: %v", err)
	}

	if stored.ID.String() != minted.ID || stored.UserID != owner.userID || stored.Scope != storage.APITokenScopeWrite {
		t.Errorf("stored token = %+v, want the minted write token of the owner", stored)
	}

	list, raw := listTokens(t, owner, baseURL)
	if len(list.Tokens) != 1 || list.Tokens[0].ID != minted.ID {
		t.Fatalf("list = %+v, want the one minted token", list.Tokens)
	}

	if bytes.Contains(raw, []byte(minted.Secret)) || bytes.Contains(raw, []byte("secret")) {
		t.Error("the list carries a secret field or the secret itself")
	}
}

func TestMintingATokenRefusesAnInvalidRequest(t *testing.T) {
	serial(t)

	store, baseURL := graphHandlers(t)
	owner := signIn(t, store, baseURL, testEmail)

	tests := []struct {
		name string
		body string
	}{
		{"empty name", mintBody("  ", "read", 30)},
		{"overlong name", mintBody(strings.Repeat("n", 101), "read", 30)},
		{"unknown scope", mintBody("agent", "admin", 30)},
		{"empty scope", mintBody("agent", "", 30)},
		{"no lifetime", mintBody("agent", "read", 0)},
		{"negative lifetime", mintBody("agent", "read", -1)},
		{"lifetime above a year", mintBody("agent", "read", 366)},
		{"unknown field", `{"name":"agent","scope":"read","expires_in_days":30,"user_id":"x"}`},
		{"not json", `nope`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			resp, _ := mint(t, owner, baseURL, test.body)
			if resp.StatusCode < 400 || resp.StatusCode >= 500 {
				t.Fatalf("status = %d, want a 4xx refusal", resp.StatusCode)
			}
		})
	}

	if got := store.CountAPITokens(); got != 0 {
		t.Errorf("%d tokens stored after only refused requests, want none", got)
	}
}

func TestMintingATokenAcceptsTheLongestLifetime(t *testing.T) {
	serial(t)

	store, baseURL := graphHandlers(t)
	owner := signIn(t, store, baseURL, testEmail)

	resp, _ := mint(t, owner, baseURL, mintBody("yearly", "read", 365))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusCreated)
	}
}

func TestMintingATokenNeedsASessionAndACSRFToken(t *testing.T) {
	serial(t)

	store, baseURL := graphHandlers(t)
	owner := signIn(t, store, baseURL, testEmail)

	noCSRF := do(t, owner.client, http.MethodPost, baseURL+"/api/v1/tokens", mintBody("agent", "read", 30), "")
	if noCSRF.StatusCode != http.StatusForbidden {
		t.Errorf("mint without a CSRF token: status = %d, want %d", noCSRF.StatusCode, http.StatusForbidden)
	}

	anonymous := newCookieClient(t)

	for _, call := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/tokens", ""},
		{http.MethodPost, "/api/v1/tokens", mintBody("agent", "read", 30)},
		{http.MethodDelete, "/api/v1/tokens/" + "00000000-0000-4000-8000-000000000001", ""},
	} {
		resp := do(t, anonymous, call.method, baseURL+call.path, call.body, owner.csrf)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s without a session: status = %d, want %d",
				call.method, call.path, resp.StatusCode, http.StatusUnauthorized)
		}
	}

	if got := store.CountAPITokens(); got != 0 {
		t.Errorf("%d tokens stored after refused requests, want none", got)
	}
}

func TestMintingStopsAtTheLiveTokenCap(t *testing.T) {
	serial(t)

	store, baseURL := graphHandlers(t)
	owner := signIn(t, store, baseURL, testEmail)

	var first mintedBody

	for i := range 10 {
		resp, minted := mint(t, owner, baseURL, mintBody(fmt.Sprintf("agent %d", i), "read", 30))
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("token %d: status = %d, want %d", i, resp.StatusCode, http.StatusCreated)
		}

		if i == 0 {
			first = minted
		}
	}

	if resp, _ := mint(t, owner, baseURL, mintBody("one too many", "read", 30)); resp.StatusCode != http.StatusConflict {
		t.Fatalf("token 11: status = %d, want %d", resp.StatusCode, http.StatusConflict)
	}

	revoked := do(t, owner.client, http.MethodDelete, baseURL+"/api/v1/tokens/"+first.ID, "", owner.csrf)
	if revoked.StatusCode != http.StatusNoContent {
		t.Fatalf("revoke: status = %d, want %d", revoked.StatusCode, http.StatusNoContent)
	}

	if resp, _ := mint(t, owner, baseURL, mintBody("after a revoke", "read", 30)); resp.StatusCode != http.StatusCreated {
		t.Fatalf("a revoked token still counts: status = %d, want %d", resp.StatusCode, http.StatusCreated)
	}
}

func TestRevokingATokenMarksItAndRefusesAnotherAccountsTokenAsMissing(t *testing.T) {
	serial(t)

	store, baseURL := graphHandlers(t)
	owner := signIn(t, store, baseURL, testEmail)
	other := signIn(t, store, baseURL, testOtherEmail)

	_, minted := mint(t, owner, baseURL, mintBody("agent", "read", 30))

	revoke := func(session *testSession, id string) *http.Response {
		return do(t, session.client, http.MethodDelete, baseURL+"/api/v1/tokens/"+id, "", session.csrf)
	}

	hidden := readRefusal(t, revoke(other, minted.ID))
	never := readRefusal(t, revoke(other, "00000000-0000-4000-8000-000000000001"))
	garbled := readRefusal(t, revoke(other, "not-a-uuid"))

	if hidden != never || never != garbled {
		t.Fatalf("answers differ: hidden %+v, missing %+v, unparseable %+v", hidden, never, garbled)
	}

	if hidden.status != http.StatusNotFound {
		t.Errorf("status = %d, want %d", hidden.status, http.StatusNotFound)
	}

	list, _ := listTokens(t, owner, baseURL)
	if len(list.Tokens) != 1 || list.Tokens[0].RevokedAt != nil {
		t.Fatalf("the other account's attempt changed the token: %+v", list.Tokens)
	}

	if resp := revoke(owner, minted.ID); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("revoke: status = %d, want %d", resp.StatusCode, http.StatusNoContent)
	}

	list, _ = listTokens(t, owner, baseURL)
	if len(list.Tokens) != 1 || list.Tokens[0].RevokedAt == nil {
		t.Fatalf("the token is not marked revoked: %+v", list.Tokens)
	}

	stored, err := store.APITokens().FindByHash(t.Context(), apitoken.Hash(minted.Secret))
	if err != nil {
		t.Fatalf("find the revoked token: %v", err)
	}

	if stored.Usable(testNow) {
		t.Error("a revoked token is still usable")
	}

	// A second revoke is not an error the caller can use to tell the
	// states apart from a missing one: the token is still there.
	if resp := revoke(owner, minted.ID); resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotFound {
		t.Errorf("second revoke: status = %d, want 204 or 404", resp.StatusCode)
	}
}

// SPDX-License-Identifier: Elastic-2.0

package dbtest

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	accounts "github.com/ostendorf-cloud/accounts-go"
)

// Session gives an existing application account a shared session for API tests.
func Session(t *testing.T, pool *pgxpool.Pool, id uuid.UUID, email string) *http.Cookie {
	t.Helper()
	store, err := (accounts.PostgresConfig{}).NewPostgres(pool)
	if err != nil {
		t.Fatal(err)
	}
	var raw [32]byte
	rand.Read(raw[:])
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	now := time.Now()
	err = store.Create(t.Context(), accounts.Credential{Account: accounts.Account{ID: id, Email: email}, EmailKey: email}, accounts.Session{ID: uuid.New(), TokenHash: sha256.Sum256([]byte(token)), CSRFHash: sha256.Sum256([]byte(testProof(token))), CreatedAt: now, ExpiresAt: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: "__Host-calbridge_session", Value: token, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode}
}

func testProof(token string) string {
	digest := sha256.Sum256([]byte("test proof " + token))
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

// AddSession supplies both browser cookies and the matching header.
func AddSession(r *http.Request, c *http.Cookie) {
	r.AddCookie(c)
	proof := testProof(c.Value)
	r.AddCookie(&http.Cookie{Name: "__Host-calbridge_csrf", Value: proof, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	r.Header.Set("X-CSRF-Token", proof)
}

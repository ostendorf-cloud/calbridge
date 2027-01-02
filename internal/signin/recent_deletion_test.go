// SPDX-License-Identifier: Elastic-2.0

package signin

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	accounts "github.com/ostendorf-cloud/accounts-go"
)

// intentStore answers one session and keeps the deletion request. Any other call panics.
type intentStore struct {
	storage
	credential accounts.Credential
	csrf       [32]byte
	intent     *accounts.DeletionIntent
}

func (s intentStore) Active(context.Context, [32]byte, time.Time) (accounts.Credential, [32]byte, error) {
	return s.credential, s.csrf, nil
}

func (s intentStore) RequestDeletion(_ context.Context, _ accounts.Credential, _ [32]byte, _ accounts.Clock, v accounts.DeletionIntent) (bool, error) {
	*s.intent = v
	return true, nil
}

// Without the marker of RecentDeletionStore accounts-go refuses the request before the store sees it.
func TestWrapperForwardsARecentDeletion(t *testing.T) {
	t.Parallel()
	secret := func(fill string) string {
		return base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat(fill, 32)))
	}
	token, csrf := secret("t"), secret("c")
	const email = "first@example.org"
	store := intentStore{
		credential: accounts.Credential{Account: accounts.Account{ID: uuid.New(), Email: email}, EmailKey: email},
		csrf:       sha256.Sum256([]byte(csrf)),
		intent:     &accounts.DeletionIntent{},
	}
	svc, err := accounts.New(accounts.Config{
		Store: verifiedStore{store}, Clock: clock{}, Lifetime: time.Hour,
		Admit: func(context.Context, accounts.Account) bool { return true },
		Allow: func(context.Context, string) bool { return true },
	})
	if err != nil {
		t.Fatal(err)
	}
	// The queue takes the mail and never sends it.
	svc, err = svc.WithMail(accounts.MailConfig{Mail: delivery{}, Submit: func(func(context.Context)) bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	svc, err = svc.WithDeletion(accounts.DeletionConfig{Cleanup: func(context.Context, uuid.UUID, time.Time) (bool, error) { return false, nil }})
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := svc.DeleteAccount(t.Context(), token, csrf, accounts.DeletionProof{})
	if err != nil || outcome != accounts.DeletionPending {
		t.Fatalf("request = %q, %v", outcome, err)
	}
	got := *store.intent
	if got.MaxAge != 10*time.Minute || got.Password || got.Challenge != nil || got.Link == nil || !got.FirstFactors.Password || got.FirstFactors.EmailSignIn {
		t.Errorf("the store got %+v", got)
	}
}

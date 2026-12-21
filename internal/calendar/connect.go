// SPDX-License-Identifier: Elastic-2.0

package calendar

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/calbridge/internal/invitation"
)

// ConnectAttemptLifetime is how long a started connect can be finished.
const ConnectAttemptLifetime = 10 * time.Minute

// ErrAttempt is the one answer for a connect that cannot be finished: no attempt for the browser,
// a wrong state, another provider or an attempt that is over. The attempt is gone then too.
var ErrAttempt = errors.New("calendar: the connect attempt is not valid")

// connectProviders are the providers the connect flow serves.
var connectProviders = map[string]bool{"google": true, "microsoft": true}

// Started is a connect that has begun. The browser token goes into the cookie of the browser.
// The state goes to the provider. The verifier stays here and goes to the provider as its
// challenge.
type Started struct {
	BrowserToken string
	State        string
	Verifier     string
}

// ConnectAttempt is a connect taken back at the callback.
type ConnectAttempt struct {
	Verifier string
	// AccountID is the account that started the connect.
	AccountID uuid.UUID
}

func (s *Store) random() io.Reader {
	if s.Random != nil {
		return s.Random
	}
	return invitation.RandomSource()
}

// StartConnect begins the connect of a provider account for the account. It deletes the attempts
// that are over and stores a new one.
func (s *Store) StartConnect(ctx context.Context, provider string, account uuid.UUID) (Started, error) {
	if !connectProviders[provider] {
		return Started{}, fmt.Errorf("calendar: %q cannot be connected by a browser", provider)
	}
	browser, browserHash, err := invitation.NewToken(s.random())
	if err != nil {
		return Started{}, err
	}
	state, stateHash, err := invitation.NewToken(s.random())
	if err != nil {
		return Started{}, err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return Started{}, fmt.Errorf("make id: %w", err)
	}
	now := s.now()
	started := Started{BrowserToken: browser, State: state, Verifier: connector.NewVerifier()}
	q := sqlcgen.New(s.Pool)
	if err := q.DeleteExpiredConnectAttempts(ctx, now); err != nil {
		return Started{}, fmt.Errorf("delete expired connects: %w", err)
	}
	if err := q.InsertConnectAttempt(ctx, sqlcgen.InsertConnectAttemptParams{
		ID: id, BrowserHash: browserHash, StateHash: stateHash, CodeVerifier: started.Verifier,
		Provider: provider, AccountID: account, Now: now, ExpiresAt: now.Add(ConnectAttemptLifetime),
	}); err != nil {
		return Started{}, fmt.Errorf("insert connect: %w", err)
	}
	return started, nil
}

// TakeConnect deletes the connect of the browser token and returns it. It can be taken once. The
// state must match in constant time, the provider must be the one that started it and the attempt
// must not be over. Any mismatch is ErrAttempt, and the attempt is gone then too, so a guess is
// worth one try.
func (s *Store) TakeConnect(ctx context.Context, provider, browserToken, state string) (ConnectAttempt, error) {
	browserHash, err := invitation.ParseToken(browserToken)
	if err != nil {
		return ConnectAttempt{}, ErrAttempt
	}
	row, err := sqlcgen.New(s.Pool).TakeConnectAttempt(ctx, browserHash)
	if db.IsNoRows(err) {
		return ConnectAttempt{}, ErrAttempt
	}
	if err != nil {
		return ConnectAttempt{}, fmt.Errorf("take connect: %w", err)
	}
	stateHash, err := invitation.ParseToken(state)
	if err != nil || subtle.ConstantTimeCompare(stateHash, row.StateHash) != 1 ||
		row.Provider != provider || !s.now().Before(row.ExpiresAt) {
		return ConnectAttempt{}, ErrAttempt
	}
	return ConnectAttempt{Verifier: row.CodeVerifier, AccountID: row.AccountID}, nil
}

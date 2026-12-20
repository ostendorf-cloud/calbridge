// SPDX-License-Identifier: Elastic-2.0

// Package signin decides who may sign in and keeps the sessions. It follows
// decisions/0003-accounts-identities-organizations.md: an identity belongs to one account, and
// identities are never merged by e-mail address. ResolveSignIn is the one place that decides
// registration.
//
// Tokens (the browser token of a sign-in, the state, the nonce and the session token) are 32
// random bytes in base64url, made and checked like the token of an invitation. Only the SHA-256
// hash of the browser token, the state and the session token is stored.
package signin

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/calbridge/internal/invitation"
)

// The lifetimes. They are not settings.
const (
	// SessionLifetime is the absolute end of a session.
	SessionLifetime = 30 * 24 * time.Hour
	// SessionIdle is how long a session may go unused.
	SessionIdle = 7 * 24 * time.Hour
	// AttemptLifetime is how long a sign-in may take between its start and its callback.
	AttemptLifetime = 10 * time.Minute

	// touchInterval is how often a session writes its last use.
	touchInterval = time.Hour
)

// ProviderGoogle is the provider of the sign-in with Google.
const ProviderGoogle = "google"

// The errors of the sign-in. The HTTP layer maps them to the codes the app shows.
var (
	// ErrAttempt is the error of a callback that has no pending sign-in: the cookie is
	// missing or foreign, the state is wrong, the attempt is used or expired.
	ErrAttempt = errors.New("signin: no pending sign-in")
	// ErrNotAllowed is the error of an account that is disabled.
	ErrNotAllowed = errors.New("signin: the account is not allowed to sign in")
	// ErrEmailInUse is the error of an unknown identity whose verified address belongs to an
	// account. The person signs in the known way and links the identity there.
	ErrEmailInUse = errors.New("signin: the e-mail address belongs to an account")
	// ErrNotRegistered is the error of an unknown identity without an invitation.
	ErrNotRegistered = errors.New("signin: not registered")
	// ErrUnauthenticated is the error of a session token that is not valid.
	ErrUnauthenticated = errors.New("signin: no valid session")
)

// Claims is what a provider vouches for after a sign-in.
type Claims struct {
	Subject string
	// Email is verified by the provider and normalized.
	Email  string
	Name   string
	Locale string
}

// Account is the account of a session.
type Account struct {
	ID          uuid.UUID
	DisplayName string
	Locale      string
}

// Service keeps sign-ins and sessions.
type Service struct {
	Pool        *pgxpool.Pool
	Invitations *invitation.Service
	// Now is the clock. The default is the wall clock.
	Now func() time.Time
	// Random is the source of tokens and IDs. The default is crypto/rand.
	Random io.Reader
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) random() io.Reader {
	if s.Random != nil {
		return s.Random
	}
	return invitation.RandomSource()
}

// Started is a sign-in that has begun. The browser token goes into the cookie of the browser.
// The state and the nonce go to the provider. The verifier stays here and goes to the provider
// as its challenge.
type Started struct {
	BrowserToken string
	State        string
	Nonce        string
	Verifier     string
}

// Attempt is a sign-in taken back at the callback.
type Attempt struct {
	Nonce           string
	Verifier        string
	InvitationToken string
}

// Start begins a sign-in. It deletes the attempts that are over and stores a new one. The
// invitation token, which may be empty, is checked for its shape only: whether it is valid is
// decided at the callback, in ResolveSignIn.
func (s *Service) Start(ctx context.Context, provider, invitationToken string) (Started, error) {
	if invitationToken != "" {
		if _, err := invitation.ParseToken(invitationToken); err != nil {
			return Started{}, invitation.ErrInvalid
		}
	}
	browser, browserHash, err := invitation.NewToken(s.random())
	if err != nil {
		return Started{}, err
	}
	state, stateHash, err := invitation.NewToken(s.random())
	if err != nil {
		return Started{}, err
	}
	nonce, _, err := invitation.NewToken(s.random())
	if err != nil {
		return Started{}, err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return Started{}, fmt.Errorf("make id: %w", err)
	}
	now := s.now()
	started := Started{BrowserToken: browser, State: state, Nonce: nonce, Verifier: connector.NewVerifier()}
	var invite *string
	if invitationToken != "" {
		invite = &invitationToken
	}
	q := sqlcgen.New(s.Pool)
	if err := q.DeleteExpiredSigninAttempts(ctx, now); err != nil {
		return Started{}, fmt.Errorf("delete expired sign-ins: %w", err)
	}
	if err := q.InsertSigninAttempt(ctx, sqlcgen.InsertSigninAttemptParams{
		ID: id, BrowserHash: browserHash, StateHash: stateHash, Nonce: nonce, CodeVerifier: started.Verifier,
		InvitationToken: invite, Provider: provider, Now: now, ExpiresAt: now.Add(AttemptLifetime),
	}); err != nil {
		return Started{}, fmt.Errorf("insert sign-in: %w", err)
	}
	return started, nil
}

// Take deletes the sign-in of the browser token and returns it. It can be taken once. The
// state must match in constant time and the attempt must not be over. Any mismatch is
// ErrAttempt, and the attempt is gone then too, so a guess is worth one try.
func (s *Service) Take(ctx context.Context, provider, browserToken, state string) (Attempt, error) {
	browserHash, err := invitation.ParseToken(browserToken)
	if err != nil {
		return Attempt{}, ErrAttempt
	}
	row, err := sqlcgen.New(s.Pool).TakeSigninAttempt(ctx, browserHash)
	if db.IsNoRows(err) {
		return Attempt{}, ErrAttempt
	}
	if err != nil {
		return Attempt{}, fmt.Errorf("take sign-in: %w", err)
	}
	stateHash, err := invitation.ParseToken(state)
	if err != nil || subtle.ConstantTimeCompare(stateHash, row.StateHash) != 1 ||
		row.Provider != provider || !s.now().Before(row.ExpiresAt) {
		return Attempt{}, ErrAttempt
	}
	a := Attempt{Nonce: row.Nonce, Verifier: row.CodeVerifier}
	if row.InvitationToken != nil {
		a.InvitationToken = *row.InvitationToken
	}
	return a, nil
}

// ResolveSignIn decides which account a sign-in is, inside the transaction tx of the caller.
// It is the one place that decides registration, and the only caller of Redeem and the only
// writer of an identity. Opening registration changes only this function. In order:
//
//  1. An identity that is known signs in, and its address and last use are refreshed. A
//     disabled account is ErrNotAllowed.
//  2. An unknown identity whose verified address belongs to an account is ErrEmailInUse.
//     Nothing is merged: the person signs in the known way and links the identity there.
//  3. An unknown identity with an invitation token redeems the invitation and gets its
//     identity in the same transaction. The errors of the invitation pass through.
//  4. Anything else is ErrNotRegistered.
func (s *Service) ResolveSignIn(ctx context.Context, tx pgx.Tx, provider string, claims Claims, invitationToken string) (uuid.UUID, error) {
	q := sqlcgen.New(tx)
	now := s.now()

	known, err := q.GetIdentityByProviderSubject(ctx, sqlcgen.GetIdentityByProviderSubjectParams{
		Provider: provider, Subject: claims.Subject,
	})
	switch {
	case err == nil:
		account, err := q.GetAccount(ctx, known.AccountID)
		if err != nil {
			return uuid.Nil, fmt.Errorf("read account: %w", err)
		}
		if account.State != "active" {
			return uuid.Nil, ErrNotAllowed
		}
		if err := q.TouchIdentity(ctx, sqlcgen.TouchIdentityParams{ID: known.ID, Email: claims.Email, Now: now}); err != nil {
			return uuid.Nil, fmt.Errorf("touch identity: %w", err)
		}
		return known.AccountID, nil
	case !db.IsNoRows(err):
		return uuid.Nil, fmt.Errorf("read identity: %w", err)
	}

	inUse, err := q.ExistsAccountWithEmail(ctx, claims.Email)
	if err != nil {
		return uuid.Nil, fmt.Errorf("check e-mail address: %w", err)
	}
	if inUse {
		return uuid.Nil, ErrEmailInUse
	}

	if invitationToken == "" {
		return uuid.Nil, ErrNotRegistered
	}
	redeemed, err := s.Invitations.Redeem(ctx, tx, invitationToken, claims.Email, claims.Name, claims.Locale)
	if err != nil {
		return uuid.Nil, err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.Nil, fmt.Errorf("make id: %w", err)
	}
	if _, err := q.InsertIdentity(ctx, sqlcgen.InsertIdentityParams{
		ID: id, AccountID: redeemed.AccountID, Provider: provider, Subject: claims.Subject, Email: claims.Email, Now: now,
	}); err != nil {
		return uuid.Nil, fmt.Errorf("insert identity: %w", err)
	}
	return redeemed.AccountID, nil
}

// SignIn resolves the sign-in and opens a session in one transaction. It returns the account
// and the token of the new session.
func (s *Service) SignIn(ctx context.Context, provider string, claims Claims, invitationToken string) (uuid.UUID, string, error) {
	var (
		accountID uuid.UUID
		token     string
	)
	err := db.InPgxTx(ctx, s.Pool, func(tx pgx.Tx) error {
		var err error
		if accountID, err = s.ResolveSignIn(ctx, tx, provider, claims, invitationToken); err != nil {
			return err
		}
		token, err = s.CreateSession(ctx, tx, accountID)
		return err
	})
	if err != nil {
		return uuid.Nil, "", err
	}
	return accountID, token, nil
}

// CreateSession opens a session for the account and returns its token. Only the hash of the
// token is stored.
func (s *Service) CreateSession(ctx context.Context, tx pgx.Tx, accountID uuid.UUID) (string, error) {
	token, hash, err := invitation.NewToken(s.random())
	if err != nil {
		return "", err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return "", fmt.Errorf("make id: %w", err)
	}
	now := s.now()
	if err := sqlcgen.New(tx).InsertSession(ctx, sqlcgen.InsertSessionParams{
		ID: id, AccountID: accountID, TokenHash: hash, Now: now, ExpiresAt: now.Add(SessionLifetime),
	}); err != nil {
		return "", fmt.Errorf("insert session: %w", err)
	}
	return token, nil
}

// Authenticate returns the account of a session token. A token that is unknown, revoked, past
// its end or idle too long, or of a disabled account, is ErrUnauthenticated. It records the
// use at most once an hour.
func (s *Service) Authenticate(ctx context.Context, token string) (Account, error) {
	hash, err := invitation.ParseToken(token)
	if err != nil {
		return Account{}, ErrUnauthenticated
	}
	now := s.now()
	q := sqlcgen.New(s.Pool)
	row, err := q.GetActiveSessionByTokenHash(ctx, sqlcgen.GetActiveSessionByTokenHashParams{
		TokenHash: hash, Now: now, IdleSince: now.Add(-SessionIdle),
	})
	if db.IsNoRows(err) {
		return Account{}, ErrUnauthenticated
	}
	if err != nil {
		return Account{}, fmt.Errorf("read session: %w", err)
	}
	if now.Sub(row.LastSeenAt) >= touchInterval {
		if err := q.TouchSession(ctx, sqlcgen.TouchSessionParams{ID: row.SessionID, Now: now}); err != nil {
			return Account{}, fmt.Errorf("touch session: %w", err)
		}
	}
	return Account{ID: row.AccountID, DisplayName: row.DisplayName, Locale: row.Locale}, nil
}

// RevokeSession ends the session of the token. An unknown token does nothing.
func (s *Service) RevokeSession(ctx context.Context, token string) error {
	hash, err := invitation.ParseToken(token)
	if err != nil {
		return nil
	}
	if err := sqlcgen.New(s.Pool).RevokeSession(ctx, sqlcgen.RevokeSessionParams{TokenHash: hash, Now: s.now()}); err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	return nil
}

// PersonalOrganizationID returns the ID of the personal organization of an account.
func (s *Service) PersonalOrganizationID(ctx context.Context, accountID uuid.UUID) (uuid.UUID, error) {
	row, err := sqlcgen.New(s.Pool).GetPersonalOrganizationOfAccount(ctx, accountID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("read personal organization: %w", err)
	}
	return row.ID, nil
}

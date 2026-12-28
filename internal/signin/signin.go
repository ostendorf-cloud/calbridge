// SPDX-License-Identifier: Elastic-2.0

// Package signin decides who may sign in and keeps the sessions. It follows
// decisions/0003-accounts-identities-organizations.md: an identity belongs to one account, and
// identities are never merged by e-mail address. ResolveSignIn is the one place that decides
// registration, and ResolveSignIn, LinkIdentity and AddPasskey are the only writers of identities.
// Removing the last identity of an account is refused (decisions/0006). A passkey is an identity
// too and never registers an account (decisions/0011-passkeys.md).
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

	"github.com/go-webauthn/webauthn/webauthn"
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

// The providers of the sign-in.
const (
	// ProviderGoogle is the provider of the sign-in with Google.
	ProviderGoogle = "google"
	// ProviderOIDC identifies the operator’s issuer.
	ProviderOIDC = "oidc"
	// ProviderMicrosoft is the provider of the sign-in with Microsoft.
	ProviderMicrosoft = "microsoft"
	// ProviderApple is the provider of the sign-in with Apple.
	ProviderApple = "apple"
)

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
	// ErrIdentityInUse is the error of a link whose identity belongs to another account.
	ErrIdentityInUse = errors.New("signin: the identity belongs to another account")
	// ErrLastIdentity is the error of removing the last identity of an account.
	ErrLastIdentity = errors.New("signin: the last identity cannot be removed")
	// ErrNotFound is the error of an identity that is unknown or belongs to another account.
	ErrNotFound = errors.New("signin: not found")
)

// Claims is what a provider vouches for after a sign-in.
type Claims struct {
	Issuer  string
	Subject string
	// Email is verified by the provider and normalized.
	Email  string
	Name   string
	Locale string
	// Relay marks an address that the provider made up for calbridge, like the private relay
	// address of Apple. It is kept as it comes and never decides that an address is in use.
	Relay bool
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
	// WebAuthn is the relying party of the passkeys. Nil means passkeys are off.
	WebAuthn *webauthn.WebAuthn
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
	// LinkAccountID is the account that links an identity. It is uuid.Nil for a sign-in.
	LinkAccountID uuid.UUID
}

// Start begins a sign-in. It deletes the attempts that are over and stores a new one. The
// invitation token, which may be empty, is checked for its shape only: whether it is valid is
// decided at the callback, in ResolveSignIn.
func (s *Service) Start(ctx context.Context, provider, invitationToken string) (Started, error) {
	return s.start(ctx, provider, invitationToken, uuid.Nil)
}

// StartLink begins the link of an identity to the account. The callback must come back with a
// session of the same account.
func (s *Service) StartLink(ctx context.Context, provider string, accountID uuid.UUID) (Started, error) {
	return s.start(ctx, provider, "", accountID)
}

func (s *Service) start(ctx context.Context, provider, invitationToken string, linkAccountID uuid.UUID) (Started, error) {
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
	var link *uuid.UUID
	if linkAccountID != uuid.Nil {
		link = &linkAccountID
	}
	q := sqlcgen.New(s.Pool)
	if err := q.DeleteExpiredSigninAttempts(ctx, now); err != nil {
		return Started{}, fmt.Errorf("delete expired sign-ins: %w", err)
	}
	if err := q.InsertSigninAttempt(ctx, sqlcgen.InsertSigninAttemptParams{
		ID: id, BrowserHash: browserHash, StateHash: stateHash, Nonce: nonce, CodeVerifier: started.Verifier,
		InvitationToken: invite, Provider: provider, LinkAccountID: link, Now: now, ExpiresAt: now.Add(AttemptLifetime),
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
	if row.LinkAccountID != nil {
		a.LinkAccountID = *row.LinkAccountID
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
//     Nothing is merged: the person signs in the known way and links the identity there. A
//     relay address skips this step: it says nothing about who holds a real address.
//  3. An unknown identity with an invitation token redeems the invitation and gets its
//     identity in the same transaction. The errors of the invitation pass through.
//  4. Anything else is ErrNotRegistered.
func (s *Service) ResolveSignIn(ctx context.Context, tx pgx.Tx, provider string, claims Claims, invitationToken string) (uuid.UUID, error) {
	q := sqlcgen.New(tx)
	now := s.now()

	known, err := q.GetIdentityByProviderSubject(ctx, sqlcgen.GetIdentityByProviderSubjectParams{
		Provider: provider, Issuer: claims.Issuer, Subject: claims.Subject,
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

	if !claims.Relay {
		inUse, err := q.ExistsAccountWithEmail(ctx, claims.Email)
		if err != nil {
			return uuid.Nil, fmt.Errorf("check e-mail address: %w", err)
		}
		if inUse {
			return uuid.Nil, ErrEmailInUse
		}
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
	if err := s.addIdentity(ctx, tx, redeemed.AccountID, id, provider, claims); err != nil {
		return uuid.Nil, err
	}
	return redeemed.AccountID, nil
}

// addIdentity inserts the identity and writes its audit entry into the personal organization of
// the account. It sets the organization of the transaction, so row-level security lets the
// entry in.
func (s *Service) addIdentity(ctx context.Context, tx pgx.Tx, accountID, id uuid.UUID, provider string, claims Claims) error {
	now := s.now()
	q := sqlcgen.New(tx)
	if _, err := q.InsertIdentity(ctx, sqlcgen.InsertIdentityParams{
		ID: id, AccountID: accountID, Provider: provider, Issuer: claims.Issuer, Subject: claims.Subject, Email: claims.Email, Now: now,
	}); err != nil {
		return fmt.Errorf("insert identity: %w", err)
	}
	return s.auditIdentity(ctx, tx, accountID, id, "identity.added")
}

func (s *Service) auditIdentity(ctx context.Context, tx pgx.Tx, accountID, identityID uuid.UUID, action string) error {
	q := sqlcgen.New(tx)
	org, err := q.GetPersonalOrganizationOfAccount(ctx, accountID)
	if err != nil {
		return fmt.Errorf("read personal organization: %w", err)
	}
	if err := db.SetOrganization(ctx, tx, org.ID); err != nil {
		return err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("make id: %w", err)
	}
	if err := q.InsertAuditEvent(ctx, sqlcgen.InsertAuditEventParams{
		ID: id, OrganizationID: org.ID, ActorAccountID: &accountID, Action: action,
		SubjectType: "identity", SubjectID: identityID, At: s.now(),
	}); err != nil {
		return fmt.Errorf("write audit entry: %w", err)
	}
	return nil
}

// LinkIdentity adds the identity to the account, inside the transaction tx of the caller. It
// never compares e-mail addresses: the person is signed in, and that is the proof. An identity
// that is on the account already is touched and nothing else happens. An identity of another
// account is ErrIdentityInUse and nothing is written.
func (s *Service) LinkIdentity(ctx context.Context, tx pgx.Tx, accountID uuid.UUID, provider string, claims Claims) error {
	q := sqlcgen.New(tx)
	known, err := q.GetIdentityByProviderSubject(ctx, sqlcgen.GetIdentityByProviderSubjectParams{
		Provider: provider, Issuer: claims.Issuer, Subject: claims.Subject,
	})
	switch {
	case err == nil:
		if known.AccountID != accountID {
			return ErrIdentityInUse
		}
		if err := q.TouchIdentity(ctx, sqlcgen.TouchIdentityParams{ID: known.ID, Email: claims.Email, Now: s.now()}); err != nil {
			return fmt.Errorf("touch identity: %w", err)
		}
		return nil
	case !db.IsNoRows(err):
		return fmt.Errorf("read identity: %w", err)
	}
	id, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("make id: %w", err)
	}
	err = s.addIdentity(ctx, tx, accountID, id, provider, claims)
	if db.IsUniqueViolation(err, "identities_provider_subject_key") {
		return ErrIdentityInUse
	}
	return err
}

// Link runs LinkIdentity in one transaction.
func (s *Service) Link(ctx context.Context, provider string, claims Claims, accountID uuid.UUID) error {
	return db.InPgxTx(ctx, s.Pool, func(tx pgx.Tx) error {
		return s.LinkIdentity(ctx, tx, accountID, provider, claims)
	})
}

// Identity is a sign-in identity of an account. The subject stays inside.
type Identity struct {
	ID         uuid.UUID
	Provider   string
	Email      string
	CreatedAt  time.Time
	LastUsedAt time.Time
}

// IdentityCursor is the position after the last identity of a page.
type IdentityCursor struct {
	At time.Time
	ID uuid.UUID
}

// IdentityPage is a page of identities. Next is nil on the last page.
type IdentityPage struct {
	Items []Identity
	Next  *IdentityCursor
}

// ListIdentities returns up to limit identities of the account, the oldest first, after the
// cursor, which may be nil.
func (s *Service) ListIdentities(ctx context.Context, accountID uuid.UUID, limit int, cursor *IdentityCursor) (IdentityPage, error) {
	// One row more than the page tells whether another page follows.
	p := sqlcgen.ListIdentitiesOfAccountParams{AccountID: accountID, RowLimit: int32(limit) + 1} //nolint:gosec // G115: the contract bounds the limit.
	if cursor != nil {
		p.CursorAt, p.CursorID = &cursor.At, &cursor.ID
	}
	rows, err := sqlcgen.New(s.Pool).ListIdentitiesOfAccount(ctx, p)
	if err != nil {
		return IdentityPage{}, fmt.Errorf("list identities: %w", err)
	}
	var page IdentityPage
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[limit-1]
		page.Next = &IdentityCursor{At: last.CreatedAt, ID: last.ID}
	}
	page.Items = make([]Identity, 0, len(rows))
	for _, r := range rows {
		page.Items = append(page.Items, Identity{ID: r.ID, Provider: r.Provider, Email: r.Email, CreatedAt: r.CreatedAt, LastUsedAt: r.LastUsedAt})
	}
	return page, nil
}

// RemoveIdentity removes an identity of the account. It locks the account first, so two
// parallel removals see each other's result. An identity that is unknown or of another account
// is ErrNotFound, and the last identity of the account is ErrLastIdentity.
func (s *Service) RemoveIdentity(ctx context.Context, accountID, identityID uuid.UUID) error {
	return db.InPgxTx(ctx, s.Pool, func(tx pgx.Tx) error {
		q := sqlcgen.New(tx)
		if _, err := q.LockAccount(ctx, accountID); err != nil {
			if db.IsNoRows(err) {
				return ErrNotFound
			}
			return fmt.Errorf("lock account: %w", err)
		}
		if _, err := q.GetIdentityOfAccount(ctx, sqlcgen.GetIdentityOfAccountParams{ID: identityID, AccountID: accountID}); err != nil {
			if db.IsNoRows(err) {
				return ErrNotFound
			}
			return fmt.Errorf("read identity: %w", err)
		}
		n, err := q.CountIdentitiesOfAccount(ctx, accountID)
		if err != nil {
			return fmt.Errorf("count identities: %w", err)
		}
		if n <= 1 {
			return ErrLastIdentity
		}
		if err := q.DeleteIdentity(ctx, sqlcgen.DeleteIdentityParams{ID: identityID, AccountID: accountID}); err != nil {
			return fmt.Errorf("delete identity: %w", err)
		}
		return s.auditIdentity(ctx, tx, accountID, identityID, "identity.removed")
	})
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

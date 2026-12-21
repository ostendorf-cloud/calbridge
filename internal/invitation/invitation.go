// SPDX-License-Identifier: Elastic-2.0

// Package invitation is the model of invitations. An operator creates an invitation for one
// e-mail address and hands the link over. The sign-in redeems it once: the redemption creates
// the account, its personal organization and the owner membership.
//
// Only the SHA-256 hash of a token is stored. A token is shown once, when it is created.
package invitation

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
)

const (
	// DefaultTTL is how long an invitation is valid when the operator names no time.
	DefaultTTL = 14 * 24 * time.Hour
	// MaxTTL is the longest time an invitation can be valid.
	MaxTTL = 90 * 24 * time.Hour

	maxEmailLength = 254
	maxNoteLength  = 500
	maxNameLength  = 200

	// DefaultLocale is the language of an account that names none.
	DefaultLocale = "de"
)

// The errors of an invitation. The sign-in maps them to answers. A revoked invitation and
// an unknown one are both ErrInvalid, so a person learns nothing about which tokens exist.
var (
	ErrInvalid       = errors.New("invitation: invalid")
	ErrExpired       = errors.New("invitation: expired")
	ErrUsed          = errors.New("invitation: already used")
	ErrEmailMismatch = errors.New("invitation: e-mail does not match")
	// ErrNotFound is the error of an operation on an invitation ID that does not exist.
	ErrNotFound = errors.New("invitation: not found")
	// ErrEmail is the error of an address that is not one.
	ErrEmail = errors.New("invitation: not an e-mail address")
	// ErrTTL is the error of a time to live outside the bounds.
	ErrTTL = errors.New("invitation: the time to live is out of range")
	// ErrNote is the error of a note that is too long or not text.
	ErrNote = errors.New("invitation: the note is not valid")
)

// State is where an invitation stands.
type State string

// The states of an invitation.
const (
	StatePending State = "pending"
	StateUsed    State = "used"
	StateRevoked State = "revoked"
	StateExpired State = "expired"
)

// Invitation is an invitation as the operator sees it. It never holds the token.
type Invitation struct {
	ID              uuid.UUID
	Email           string
	Note            string
	ExpiresAt       time.Time
	UsedAt          *time.Time
	UsedByAccountID *uuid.UUID
	RevokedAt       *time.Time
	CreatedAt       time.Time
}

// State returns the state at the time now. A used invitation stays used, a revoked one
// stays revoked.
func (i Invitation) State(now time.Time) State {
	switch {
	case i.UsedAt != nil:
		return StateUsed
	case i.RevokedAt != nil:
		return StateRevoked
	case !now.Before(i.ExpiresAt):
		return StateExpired
	default:
		return StatePending
	}
}

// Created is a new invitation with its token. The token is not stored and cannot be read again.
type Created struct {
	Invitation
	Token string
}

// Redeemed is what a redemption created.
type Redeemed struct {
	AccountID      uuid.UUID
	OrganizationID uuid.UUID
}

// Service creates, lists, revokes and redeems invitations.
type Service struct {
	Pool *pgxpool.Pool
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
	return RandomSource()
}

// NormalizeEmail trims an address, sets it to lower case and checks it. It accepts a bare
// address like name@example.org and refuses a name in front of it.
func NormalizeEmail(text string) (string, error) {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == "" || len(text) > maxEmailLength {
		return "", ErrEmail
	}
	addr, err := mail.ParseAddress(text)
	if err != nil || addr.Name != "" || addr.Address != text {
		return "", ErrEmail
	}
	return text, nil
}

// Create makes an invitation for one e-mail address. A ttl of zero means DefaultTTL. The
// token in the answer is the only time it is shown.
func (s *Service) Create(ctx context.Context, email, note string, ttl time.Duration) (Created, error) {
	email, err := NormalizeEmail(email)
	if err != nil {
		return Created{}, err
	}
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > maxNoteLength || !utf8.ValidString(note) || strings.ContainsRune(note, 0) {
		return Created{}, ErrNote
	}
	if ttl == 0 {
		ttl = DefaultTTL
	}
	if ttl < time.Minute || ttl > MaxTTL {
		return Created{}, ErrTTL
	}
	token, hash, err := NewToken(s.random())
	if err != nil {
		return Created{}, err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return Created{}, fmt.Errorf("make id: %w", err)
	}
	now := s.now()
	row, err := sqlcgen.New(s.Pool).InsertInvitation(ctx, sqlcgen.InsertInvitationParams{
		ID: id, TokenHash: hash, Email: email, Note: note, ExpiresAt: now.Add(ttl), Now: now,
	})
	if err != nil {
		return Created{}, fmt.Errorf("insert invitation: %w", err)
	}
	return Created{Invitation: Invitation(row), Token: token}, nil
}

// List returns every invitation, the newest first.
func (s *Service) List(ctx context.Context) ([]Invitation, error) {
	rows, err := sqlcgen.New(s.Pool).ListInvitations(ctx)
	if err != nil {
		return nil, fmt.Errorf("list invitations: %w", err)
	}
	out := make([]Invitation, 0, len(rows))
	for _, r := range rows {
		out = append(out, Invitation(r))
	}
	return out, nil
}

// Revoke ends an invitation that is not used. Revoking a revoked invitation does nothing.
// A used invitation is ErrUsed and an unknown ID is ErrNotFound.
func (s *Service) Revoke(ctx context.Context, id uuid.UUID) error {
	q := sqlcgen.New(s.Pool)
	if _, err := q.RevokeInvitation(ctx, sqlcgen.RevokeInvitationParams{ID: id, Now: s.now()}); err == nil {
		return nil
	} else if !db.IsNoRows(err) {
		return fmt.Errorf("revoke invitation: %w", err)
	}
	row, err := q.GetInvitation(ctx, id)
	switch {
	case db.IsNoRows(err):
		return ErrNotFound
	case err != nil:
		return fmt.Errorf("read invitation: %w", err)
	case row.UsedAt != nil:
		return ErrUsed
	default:
		return nil
	}
}

// Redeem uses an invitation inside the transaction tx of the caller. It locks the invitation
// row, checks that it is unused, not revoked and not expired, and that the verified e-mail
// address of the person is the invited one. It then creates the account, the personal
// organization and the owner membership, and marks the invitation used.
//
// On an error it has created nothing, and the caller rolls the transaction back. Two
// redemptions of one token take turns on the lock: the second one finds the invitation used.
func (s *Service) Redeem(ctx context.Context, tx pgx.Tx, token, verifiedEmail, displayName, locale string) (Redeemed, error) {
	hash, err := ParseToken(token)
	if err != nil {
		return Redeemed{}, ErrInvalid
	}
	q := sqlcgen.New(tx)
	inv, err := q.LockInvitationByTokenHash(ctx, hash)
	if db.IsNoRows(err) {
		return Redeemed{}, ErrInvalid
	}
	if err != nil {
		return Redeemed{}, fmt.Errorf("lock invitation: %w", err)
	}
	now := s.now()
	switch {
	case inv.RevokedAt != nil:
		return Redeemed{}, ErrInvalid
	case inv.UsedAt != nil:
		return Redeemed{}, ErrUsed
	case !now.Before(inv.ExpiresAt):
		return Redeemed{}, ErrExpired
	}
	email, err := NormalizeEmail(verifiedEmail)
	if err != nil || email != inv.Email {
		return Redeemed{}, ErrEmailMismatch
	}

	displayName = cleanName(displayName, email)
	if locale != "de" && locale != "en" {
		locale = DefaultLocale
	}
	accountID, err := uuid.NewV7()
	if err != nil {
		return Redeemed{}, fmt.Errorf("make id: %w", err)
	}
	orgID, err := uuid.NewV7()
	if err != nil {
		return Redeemed{}, fmt.Errorf("make id: %w", err)
	}
	if _, err := q.InsertAccount(ctx, sqlcgen.InsertAccountParams{
		ID: accountID, DisplayName: displayName, Locale: locale, Now: now,
	}); err != nil {
		return Redeemed{}, fmt.Errorf("insert account: %w", err)
	}
	if _, err := q.InsertPersonalOrganization(ctx, sqlcgen.InsertPersonalOrganizationParams{
		ID: orgID, Name: displayName, OwnerAccountID: &accountID, Now: now,
	}); err != nil {
		return Redeemed{}, fmt.Errorf("insert organization: %w", err)
	}
	// The policy of the member table needs the organization, which exists only now.
	if err := db.SetOrganization(ctx, tx, orgID); err != nil {
		return Redeemed{}, err
	}
	if err := q.InsertOrganizationMember(ctx, sqlcgen.InsertOrganizationMemberParams{
		OrganizationID: orgID, AccountID: accountID, Role: "owner", Now: now,
	}); err != nil {
		return Redeemed{}, fmt.Errorf("insert membership: %w", err)
	}
	if err := q.MarkInvitationUsed(ctx, sqlcgen.MarkInvitationUsedParams{ID: inv.ID, AccountID: &accountID, Now: now}); err != nil {
		return Redeemed{}, fmt.Errorf("mark invitation used: %w", err)
	}
	return Redeemed{AccountID: accountID, OrganizationID: orgID}, nil
}

// cleanName returns the display name of a new account: the name the identity provider gave,
// trimmed and cut to a length, or the part of the e-mail address before the @.
func cleanName(name, email string) string {
	name = strings.TrimSpace(name)
	if name == "" || !utf8.ValidString(name) || strings.ContainsRune(name, 0) {
		name, _, _ = strings.Cut(email, "@")
	}
	if utf8.RuneCountInString(name) > maxNameLength {
		name = string([]rune(name)[:maxNameLength])
	}
	return name
}

// SPDX-License-Identifier: Elastic-2.0

// Package legacy creates pre-import data for upgrade and deletion tests.
package legacy

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ostendorf-cloud/calbridge/internal/invitation"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
)

const (
	maxNameLength = 200
	maxNoteLength = 500
)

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
	return invitation.RandomSource()
}

// Create makes an invitation for one e-mail address. A ttl of zero means invitation.DefaultTTL. The
// token in the answer is the only time it is shown.
func (s *Service) Create(ctx context.Context, email, note string, ttl time.Duration) (invitation.Created, error) {
	email, err := invitation.NormalizeEmail(email)
	if err != nil {
		return invitation.Created{}, err
	}
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > maxNoteLength || !utf8.ValidString(note) || strings.ContainsRune(note, 0) {
		return invitation.Created{}, invitation.ErrNote
	}
	if ttl == 0 {
		ttl = invitation.DefaultTTL
	}
	if ttl < time.Minute || ttl > invitation.MaxTTL {
		return invitation.Created{}, invitation.ErrTTL
	}
	token, hash, err := invitation.NewToken(s.random())
	if err != nil {
		return invitation.Created{}, err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return invitation.Created{}, fmt.Errorf("make id: %w", err)
	}
	now := s.now()
	row, err := sqlcgen.New(s.Pool).InsertInvitation(ctx, sqlcgen.InsertInvitationParams{
		ID: id, TokenHash: hash, Email: email, Note: note, ExpiresAt: now.Add(ttl), Now: now,
	})
	if err != nil {
		return invitation.Created{}, fmt.Errorf("insert invitation: %w", err)
	}
	return invitation.Created{Invitation: invitation.Invitation(row), Token: token}, nil
}

// List returns every invitation, the newest first.
func (s *Service) List(ctx context.Context) ([]invitation.Invitation, error) {
	rows, err := sqlcgen.New(s.Pool).ListInvitations(ctx)
	if err != nil {
		return nil, fmt.Errorf("list invitations: %w", err)
	}
	out := make([]invitation.Invitation, 0, len(rows))
	for _, r := range rows {
		out = append(out, invitation.Invitation(r))
	}
	return out, nil
}

// Revoke ends an invitation that is not used. Revoking a revoked invitation does nothing.
// A used invitation is invitation.ErrUsed and an unknown ID is invitation.ErrNotFound.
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
		return invitation.ErrNotFound
	case err != nil:
		return fmt.Errorf("read invitation: %w", err)
	case row.UsedAt != nil:
		return invitation.ErrUsed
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
	hash, err := invitation.ParseToken(token)
	if err != nil {
		return Redeemed{}, invitation.ErrInvalid
	}
	q := sqlcgen.New(tx)
	inv, err := q.LockInvitationByTokenHash(ctx, hash)
	if db.IsNoRows(err) {
		return Redeemed{}, invitation.ErrInvalid
	}
	if err != nil {
		return Redeemed{}, fmt.Errorf("lock invitation: %w", err)
	}
	now := s.now()
	switch {
	case inv.RevokedAt != nil:
		return Redeemed{}, invitation.ErrInvalid
	case inv.UsedAt != nil:
		return Redeemed{}, invitation.ErrUsed
	case !now.Before(inv.ExpiresAt):
		return Redeemed{}, invitation.ErrExpired
	}
	email, err := invitation.NormalizeEmail(verifiedEmail)
	if err != nil || email != inv.Email {
		return Redeemed{}, invitation.ErrEmailMismatch
	}

	displayName = cleanName(displayName, email)
	if locale != "de" && locale != "en" {
		locale = invitation.DefaultLocale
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

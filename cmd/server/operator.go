// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	accounts "github.com/ostendorf-cloud/accounts-go"

	"github.com/ostendorf-cloud/calbridge/internal/account"
	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/calbridge/internal/invitation"
)

type operatorInvitations struct {
	pool    *pgxpool.Pool
	service *accounts.Service
}

func (o operatorInvitations) Create(ctx context.Context, email, note string, ttl time.Duration) (invitation.Created, error) {
	email, err := invitation.NormalizeEmail(email)
	if err != nil {
		return invitation.Created{}, err
	}
	if ttl < time.Minute || ttl > invitation.MaxTTL {
		return invitation.Created{}, invitation.ErrTTL
	}
	note = strings.TrimSpace(note)
	if !utf8.ValidString(note) || utf8.RuneCountInString(note) > 500 || strings.ContainsRune(note, 0) {
		return invitation.Created{}, invitation.ErrNote
	}
	payload, err := json.Marshal(map[string]string{"note": note})
	if err != nil {
		return invitation.Created{}, fmt.Errorf("encode invitation note: %w", err)
	}
	result, err := o.service.CreateServerInvitation(ctx, accounts.InvitationInput{Delivery: "link", Email: &email, ExpiresAt: time.Now().UTC().Add(ttl), Inviter: "calbridge", Purpose: "calbridge", Payload: payload})
	if err != nil {
		return invitation.Created{}, fmt.Errorf("create invitation: %w", err)
	}
	_, token, ok := strings.Cut(*result.Link, "#")
	if !ok {
		return invitation.Created{}, errors.New("missing invitation fragment")
	}
	return invitation.Created{Invitation: invitation.Invitation{ID: result.Invitation.Id}, Token: token}, nil
}

// Include expired and revoked links as well as open and accepted ones.
func (o operatorInvitations) List(ctx context.Context) ([]invitation.Invitation, error) {
	rows, err := sqlcgen.New(o.pool).OperatorInvitations(ctx)
	if err != nil {
		return nil, fmt.Errorf("list invitations: %w", err)
	}
	out := make([]invitation.Invitation, 0, len(rows))
	for _, r := range rows {
		out = append(out, invitation.Invitation{ID: r.ID, Email: r.Email, Note: r.Note, CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt, UsedAt: r.UsedAt, RevokedAt: r.RevokedAt})
	}
	return out, nil
}

func (o operatorInvitations) Revoke(ctx context.Context, id uuid.UUID) error {
	state, err := sqlcgen.New(o.pool).OperatorInvitationState(ctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return invitation.ErrNotFound
	case err != nil:
		return fmt.Errorf("read invitation: %w", err)
	case state.Used:
		return invitation.ErrUsed
	case state.Revoked:
		return nil
	}
	err = o.service.RevokeServerInvitation(ctx, id)
	if err != nil {
		return fmt.Errorf("revoke invitation: %w", err)
	}
	return nil
}

type operatorAccounts struct {
	*account.Service
	shared *accounts.Service
}

func (o operatorAccounts) Delete(ctx context.Context, id uuid.UUID) (bool, error) {
	slog.InfoContext(ctx, "operator requested account deletion", "account_id", id)
	if err := o.shared.DeleteAccountAsOperator(ctx, id); err != nil {
		if errors.Is(err, accounts.ErrUnauthorized) {
			return false, account.ErrNotFound
		}
		return false, fmt.Errorf("request account deletion: %w", err)
	}
	if err := o.shared.RunPendingDeletions(ctx); err != nil {
		return true, fmt.Errorf("process account deletion: %w", err)
	}
	pending, err := sqlcgen.New(o.Pool).PendingDeletion(ctx, id)
	if err != nil {
		return true, fmt.Errorf("read deletion state: %w", err)
	}
	return pending, nil
}

func checkImport(ctx context.Context, pool *pgxpool.Pool) error {
	if complete, err := sqlcgen.New(pool).ImportComplete(ctx); err != nil || !complete {
		return errors.New("account import incomplete: stop writers and run migrate --import-accounts")
	}
	return nil
}

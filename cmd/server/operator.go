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
	rows, err := o.pool.Query(ctx, `SELECT i.id, i.email_key AS email, coalesce(i.payload->>'note','') AS note, i.created_at,
 i.expires_at, i.revoked_at, a.created_at AS used_at FROM accounts_go.invitations i
 LEFT JOIN accounts_go.invitation_acceptances a ON a.invitation_id=i.id
 WHERE i.issuer_id IS NULL AND i.scope IS NULL
 UNION ALL SELECT id,email,note,created_at,expires_at,revoked_at,used_at FROM public.invitations
 ORDER BY created_at DESC,id`)
	if err != nil {
		return nil, fmt.Errorf("list invitations: %w", err)
	}
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[invitation.Invitation])
}

func (o operatorInvitations) Revoke(ctx context.Context, id uuid.UUID) error {
	var used, revoked bool
	err := o.pool.QueryRow(ctx, `SELECT uses>0,revoked_at IS NOT NULL FROM accounts_go.invitations
 WHERE id=$1 AND issuer_id IS NULL AND scope IS NULL
 UNION ALL SELECT used_at IS NOT NULL,true FROM public.invitations WHERE id=$1`, id).Scan(&used, &revoked)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return invitation.ErrNotFound
	case err != nil:
		return fmt.Errorf("read invitation: %w", err)
	case used:
		return invitation.ErrUsed
	case revoked:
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
	var pending bool
	err := o.Pool.QueryRow(ctx, `SELECT completed_at IS NULL FROM accounts_go.account_deletions WHERE account_id=$1`, id).Scan(&pending)
	if err != nil {
		return true, fmt.Errorf("read deletion state: %w", err)
	}
	return pending, nil
}

func checkImport(ctx context.Context, pool *pgxpool.Pool) error {
	var complete bool
	if err := pool.QueryRow(ctx, "SELECT complete FROM public.account_import_complete").Scan(&complete); err != nil || !complete {
		return errors.New("account import incomplete: stop writers and run migrate --import-accounts")
	}
	return nil
}

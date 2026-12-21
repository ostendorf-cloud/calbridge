// SPDX-License-Identifier: Elastic-2.0

package account

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/calbridge/internal/share"
)

// The format of an export. The version goes up when a part is added.
const (
	ExportFormat  = "calbridge-account-export"
	ExportVersion = 1
)

// Export is everything stored about one account, as the account may see it. It holds no token
// hash, no audit row of the other side of a share and no account ID of another person.
type Export struct {
	Format        string         `json:"format"`
	Version       int            `json:"version"`
	ExportedAt    time.Time      `json:"exported_at"`
	Account       ExportAccount  `json:"account"`
	Organizations []ExportOrg    `json:"organizations"`
	Identities    []ExportIdent  `json:"identities"`
	Invitations   []ExportInvite `json:"invitations"`
	Shares        []ExportShare  `json:"shares"`
	Audit         []ExportAudit  `json:"audit"`
}

// ExportAccount is the row of the account.
type ExportAccount struct {
	ID          uuid.UUID `json:"id"`
	DisplayName string    `json:"display_name"`
	Locale      string    `json:"locale"`
	State       string    `json:"state"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// ExportOrg is an organization the account is a member of.
type ExportOrg struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Kind string    `json:"kind"`
	Role string    `json:"role"`
}

// ExportIdent is a way the account signs in. It holds the provider and the address the provider
// reported, never the subject.
type ExportIdent struct {
	Provider   string    `json:"provider"`
	Email      string    `json:"email"`
	CreatedAt  time.Time `json:"created_at"`
	LastUsedAt time.Time `json:"last_used_at"`
}

// ExportInvite is an invitation the account redeemed.
type ExportInvite struct {
	Email     string     `json:"email"`
	Note      string     `json:"note"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt time.Time  `json:"expires_at"`
	UsedAt    *time.Time `json:"used_at"`
}

// ExportShare is a share as the personal organization sees it.
type ExportShare struct {
	ID          uuid.UUID   `json:"id"`
	OfferedByMe bool        `json:"offered_by_me"`
	OtherName   string      `json:"other_name"`
	ToEmail     string      `json:"to_email"`
	Level       share.Level `json:"level"`
	State       share.State `json:"state"`
	ExpiresAt   time.Time   `json:"expires_at"`
	CreatedAt   time.Time   `json:"created_at"`
	AcceptedAt  *time.Time  `json:"accepted_at"`
	EndedAt     *time.Time  `json:"ended_at"`
}

// ExportAudit is an audit entry of the personal organization.
type ExportAudit struct {
	ID          uuid.UUID    `json:"id"`
	Action      share.Action `json:"action"`
	SubjectType string       `json:"subject_type"`
	SubjectID   uuid.UUID    `json:"subject_id"`
	At          time.Time    `json:"at"`
	ActorIsMe   bool         `json:"actor_is_me"`
	OtherName   string       `json:"other_name"`
}

// Export returns what is stored about the account. It reads in one read-only transaction at the
// isolation level repeatable read, so its parts match. An unknown account is ErrNotFound.
func (s *Service) Export(ctx context.Context, accountID uuid.UUID) (Export, error) {
	now := s.now()
	out := Export{
		Format: ExportFormat, Version: ExportVersion, ExportedAt: now,
		Organizations: []ExportOrg{}, Identities: []ExportIdent{}, Invitations: []ExportInvite{}, Shares: []ExportShare{}, Audit: []ExportAudit{},
	}
	err := db.InReadTx(ctx, s.Pool, func(tx pgx.Tx) error {
		q := sqlcgen.New(tx)
		acc, err := q.GetAccount(ctx, accountID)
		if db.IsNoRows(err) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read account: %w", err)
		}
		out.Account = ExportAccount{
			ID: acc.ID, DisplayName: acc.DisplayName, Locale: acc.Locale, State: acc.State,
			CreatedAt: acc.CreatedAt, UpdatedAt: acc.UpdatedAt,
		}
		// The policies of row-level security match the rows of one organization. The personal
		// organization is the one this export reads.
		org, err := q.GetPersonalOrganizationOfAccount(ctx, accountID)
		hasOrg := err == nil
		if err != nil && !db.IsNoRows(err) {
			return fmt.Errorf("read organization: %w", err)
		}
		if hasOrg {
			if err := db.SetOrganization(ctx, tx, org.ID); err != nil {
				return err
			}
		}
		orgs, err := q.ListOrganizationsOfAccount(ctx, accountID)
		if err != nil {
			return fmt.Errorf("list organizations: %w", err)
		}
		for _, o := range orgs {
			out.Organizations = append(out.Organizations, ExportOrg{ID: o.ID, Name: o.Name, Kind: o.Kind, Role: o.Role})
		}
		idents, err := q.ListIdentitiesForExport(ctx, accountID)
		if err != nil {
			return fmt.Errorf("list identities: %w", err)
		}
		for _, i := range idents {
			out.Identities = append(out.Identities, ExportIdent{Provider: i.Provider, Email: i.Email, CreatedAt: i.CreatedAt, LastUsedAt: i.LastUsedAt})
		}
		invs, err := q.ListInvitationsUsedBy(ctx, &accountID)
		if err != nil {
			return fmt.Errorf("list invitations: %w", err)
		}
		for _, i := range invs {
			out.Invitations = append(out.Invitations, ExportInvite{
				Email: i.Email, Note: i.Note, CreatedAt: i.CreatedAt, ExpiresAt: i.ExpiresAt, UsedAt: i.UsedAt,
			})
		}
		if !hasOrg {
			return nil
		}
		return exportOrganization(ctx, q, org.ID, now, &out)
	})
	if err != nil {
		return Export{}, err
	}
	return out, nil
}

// exportOrganization adds the shares and the audit entries of the personal organization.
func exportOrganization(ctx context.Context, q *sqlcgen.Queries, orgID uuid.UUID, now time.Time, out *Export) error {
	var shareCursor *share.Cursor
	for {
		params := sqlcgen.ListSharesForOrganizationPageParams{OrganizationID: orgID, RowLimit: share.MaxAuditPage + 1}
		if shareCursor != nil {
			params.CursorAt, params.CursorID = &shareCursor.At, &shareCursor.ID
		}
		rows, err := q.ListSharesForOrganizationPage(ctx, params)
		if err != nil {
			return fmt.Errorf("list shares: %w", err)
		}
		for i, r := range rows {
			if i == share.MaxAuditPage {
				last := out.Shares[len(out.Shares)-1]
				shareCursor = &share.Cursor{At: last.CreatedAt, ID: last.ID}
				break
			}
			state := share.State(r.State)
			if state == share.StateProposed && !now.Before(r.ExpiresAt) {
				state = share.StateExpired
			}
			out.Shares = append(out.Shares, ExportShare{
				ID: r.ID, OfferedByMe: r.IsOfferingSide, OtherName: r.OtherName, ToEmail: r.ToEmail,
				Level: share.Level(r.Level), State: state, ExpiresAt: r.ExpiresAt, CreatedAt: r.CreatedAt,
				AcceptedAt: r.AcceptedAt, EndedAt: r.EndedAt,
			})
		}
		if len(rows) <= share.MaxAuditPage {
			break
		}
	}
	var cursor *share.Cursor
	for {
		params := sqlcgen.ListAuditEventsForOrganizationParams{OrganizationID: orgID, RowLimit: share.MaxAuditPage + 1}
		if cursor != nil {
			params.CursorAt, params.CursorID = &cursor.At, &cursor.ID
		}
		rows, err := q.ListAuditEventsForOrganization(ctx, params)
		if err != nil {
			return fmt.Errorf("list audit entries: %w", err)
		}
		for i, r := range rows {
			if i == share.MaxAuditPage {
				last := out.Audit[len(out.Audit)-1]
				cursor = &share.Cursor{At: last.At, ID: last.ID}
				break
			}
			out.Audit = append(out.Audit, ExportAudit{
				ID: r.ID, Action: share.Action(r.Action), SubjectType: r.SubjectType, SubjectID: r.SubjectID,
				At: r.At, ActorIsMe: r.ActorAccountID != nil, OtherName: r.OtherName,
			})
		}
		if len(rows) <= share.MaxAuditPage {
			return nil
		}
	}
}

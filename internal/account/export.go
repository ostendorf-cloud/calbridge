// SPDX-License-Identifier: Elastic-2.0

package account

import (
	"context"
	"encoding/json"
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
	ExportVersion = 4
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
	// CalendarAccounts, Calendars and Connections come with version 2.
	CalendarAccounts []ExportCalendarAccount `json:"calendar_accounts"`
	Calendars        []ExportCalendar        `json:"calendars"`
	Connections      []ExportConnection      `json:"connections"`
}

// ExportCalendarAccount is a connected calendar account: the provider and the address it
// reported, the granted scopes and the state of the grant. It holds no credential and no ID of
// the provider account.
type ExportCalendarAccount struct {
	ID        uuid.UUID `json:"id"`
	Provider  string    `json:"provider"`
	Email     string    `json:"email"`
	Scopes    []string  `json:"scopes"`
	Status    string    `json:"status"`
	Reason    *string   `json:"reason"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ExportCalendar is a calendar of a connected calendar account. It holds no event and no sync
// token.
type ExportCalendar struct {
	GoneAt            *time.Time `json:"gone_at"`
	ID                uuid.UUID  `json:"id"`
	CalendarAccountID uuid.UUID  `json:"calendar_account_id"`
	Name              string     `json:"name"`
	Color             string     `json:"color"`
	AccessRole        string     `json:"access_role"`
	Tracked           bool       `json:"tracked"`
	CreatedAt         time.Time  `json:"created_at"`
}

// ExportConnection is a connection: one source calendar copied into one target calendar. The
// copies are not part of it: they hold IDs and a hash, and no content.
type ExportConnection struct {
	ID               uuid.UUID  `json:"id"`
	SourceCalendarID uuid.UUID  `json:"source_calendar_id,omitzero"`
	ShareID          *uuid.UUID `json:"share_id,omitempty"`
	TargetCalendarID uuid.UUID  `json:"target_calendar_id"`
	Level            string     `json:"level"`
	// MaxLevel is null when no highest level is set: it is the level then.
	MaxLevel  *string                `json:"max_level"`
	Rules     []ExportConnectionRule `json:"rules"`
	State     string                 `json:"state"`
	CreatedAt time.Time              `json:"created_at"`
	UpdatedAt time.Time              `json:"updated_at"`
	// The last run of the sync, and why it failed. The code is null when it worked.
	LastRunAt     *time.Time `json:"last_run_at"`
	LastSyncedAt  *time.Time `json:"last_synced_at"`
	LastErrorCode *string    `json:"last_error_code"`
}

// ExportConnectionRule is one rule of a connection, in the order it is kept. Its match can hold
// a word of a title that the person typed.
type ExportConnectionRule struct {
	Match  json.RawMessage `json:"match"`
	Action string          `json:"action"`
}

// ExportAccount is the row of the account.
type ExportAccount struct {
	Picture          []byte    `json:"picture,omitempty"`
	PictureMediaType string    `json:"picture_media_type,omitempty"`
	Email            string    `json:"email,omitempty"`
	ID               uuid.UUID `json:"id"`
	DisplayName      string    `json:"display_name"`
	Locale           string    `json:"locale"`
	State            string    `json:"state"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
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
	SourceCalendarID *uuid.UUID  `json:"source_calendar_id,omitempty"`
	ID               uuid.UUID   `json:"id"`
	OfferedByMe      bool        `json:"offered_by_me"`
	OtherName        string      `json:"other_name"`
	ToEmail          string      `json:"to_email"`
	Level            share.Level `json:"level"`
	State            share.State `json:"state"`
	ExpiresAt        time.Time   `json:"expires_at"`
	CreatedAt        time.Time   `json:"created_at"`
	AcceptedAt       *time.Time  `json:"accepted_at"`
	EndedAt          *time.Time  `json:"ended_at"`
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
		CalendarAccounts: []ExportCalendarAccount{}, Calendars: []ExportCalendar{}, Connections: []ExportConnection{},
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
		if err := exportProfile(ctx, tx, accountID, &out); err != nil {
			return err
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
		if err := exportCalendars(ctx, q, org.ID, &out); err != nil {
			return err
		}
		return exportOrganization(ctx, q, org.ID, now, &out)
	})
	if err != nil {
		return Export{}, err
	}
	return out, nil
}

// exportCalendars adds the calendar accounts, the calendars and the connections.
func exportCalendars(ctx context.Context, q *sqlcgen.Queries, orgID uuid.UUID, out *Export) error {
	grants, err := q.ListGrantsForExport(ctx, orgID)
	if err != nil {
		return fmt.Errorf("list calendar accounts: %w", err)
	}
	for _, g := range grants {
		scopes := g.Scopes
		if scopes == nil {
			scopes = []string{}
		}
		out.CalendarAccounts = append(out.CalendarAccounts, ExportCalendarAccount{
			ID: g.ID, Provider: g.Provider, Email: g.ProviderEmail, Scopes: scopes, Status: g.Status,
			Reason: g.StatusReason, CreatedAt: g.CreatedAt, UpdatedAt: g.UpdatedAt,
		})
	}
	calendars, err := q.ListCalendarsForExport(ctx, orgID)
	if err != nil {
		return fmt.Errorf("list calendars: %w", err)
	}
	for _, c := range calendars {
		out.Calendars = append(out.Calendars, ExportCalendar{
			ID: c.ID, CalendarAccountID: c.GrantID, Name: c.DisplayName, Color: c.Color,
			AccessRole: c.AccessRole, Tracked: c.Tracked, GoneAt: c.GoneAt, CreatedAt: c.CreatedAt,
		})
	}
	rules, err := q.ListConnectionRulesOfOrganization(ctx, orgID)
	if err != nil {
		return fmt.Errorf("list connection rules: %w", err)
	}
	byConnection := map[uuid.UUID][]ExportConnectionRule{}
	for _, r := range rules {
		byConnection[r.ConnectionID] = append(byConnection[r.ConnectionID], ExportConnectionRule{Match: r.Match, Action: r.Action})
	}
	connections, err := q.ListConnectionsOfOrganization(ctx, orgID)
	if err != nil {
		return fmt.Errorf("list connections: %w", err)
	}
	for _, c := range connections {
		ruleList := byConnection[c.ID]
		if ruleList == nil {
			ruleList = []ExportConnectionRule{}
		}
		if c.ShareID != nil {
			c.SourceCalendarID = uuid.Nil
			if c.LastErrorSide == nil || *c.LastErrorSide != "target" {
				c.LastErrorCode = nil
			}
		}
		out.Connections = append(out.Connections, ExportConnection{
			ID: c.ID, ShareID: c.ShareID, SourceCalendarID: c.SourceCalendarID, TargetCalendarID: c.TargetCalendarID,
			Level: c.Level, MaxLevel: c.MaxLevel, Rules: ruleList, State: c.State,
			CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
			LastRunAt: c.LastRunAt, LastSyncedAt: c.LastSyncedAt, LastErrorCode: c.LastErrorCode,
		})
	}
	return nil
}

// exportOrganization adds the shares and the audit entries of the personal organization.
func exportOrganization(ctx context.Context, q *sqlcgen.Queries, orgID uuid.UUID, now time.Time, out *Export) error {
	var shareCursor *share.Cursor
	for {
		params := sqlcgen.ListSharesForOrganizationPageParams{IncludeHidden: true, OrganizationID: orgID, RowLimit: share.MaxAuditPage + 1}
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
			if !r.IsOfferingSide {
				r.SourceCalendarID = nil
			}
			out.Shares = append(out.Shares, ExportShare{
				SourceCalendarID: r.SourceCalendarID,
				ID:               r.ID, OfferedByMe: r.IsOfferingSide, OtherName: r.OtherName, ToEmail: r.ToEmail,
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

// Read the profile and methods from the same snapshot as calendars and shares.
// An absent shared record is possible before import, when operators can still export.
func exportProfile(ctx context.Context, tx pgx.Tx, id uuid.UUID, out *Export) error {
	err := tx.QueryRow(ctx, `SELECT a.email, coalesce(p.display_name,''), p.picture, greatest(a.updated_at,p.updated_at,$2::timestamptz)
 FROM accounts_go.accounts a LEFT JOIN accounts_go.account_profiles p ON p.account_id=a.id WHERE a.id=$1`, id, out.Account.UpdatedAt).Scan(&out.Account.Email, &out.Account.DisplayName, &out.Account.Picture, &out.Account.UpdatedAt)
	if db.IsNoRows(err) {
		idents, err := sqlcgen.New(tx).ListIdentitiesForExport(ctx, id)
		if err != nil {
			return fmt.Errorf("list previous identities: %w", err)
		}
		for _, i := range idents {
			out.Identities = append(out.Identities, ExportIdent{Provider: i.Provider, Email: i.Email, CreatedAt: i.CreatedAt, LastUsedAt: i.LastUsedAt})
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("read profile: %w", err)
	}
	if len(out.Account.Picture) > 0 {
		out.Account.PictureMediaType = "image/jpeg"
	}
	rows, err := tx.Query(ctx, `SELECT CASE WHEN o.issuer='https://accounts.google.com' THEN 'google'
 WHEN o.issuer='https://appleid.apple.com' THEN 'apple'
 WHEN o.issuer LIKE 'https://login.microsoftonline.com/%' THEN 'microsoft' ELSE 'oidc' END,
 coalesce(e.email,''),o.created_at,coalesce(e.updated_at,o.created_at)
 FROM accounts_go.oidc_identities o LEFT JOIN accounts_go.oidc_identity_emails e USING(issuer,subject)
 WHERE o.account_id=$1 UNION ALL SELECT 'microsoft',coalesce(email,''),linked_at,linked_at
 FROM accounts_go.microsoft_identity_imports WHERE account_id=$1
 UNION ALL SELECT 'passkey','',created_at,updated_at FROM accounts_go.passkey_credentials WHERE account_id=$1 ORDER BY 3,1,2`, id)
	if err != nil {
		return fmt.Errorf("read sign-in methods: %w", err)
	}
	out.Identities, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ExportIdent])
	if err != nil {
		return fmt.Errorf("collect sign-in methods: %w", err)
	}
	rows, err = tx.Query(ctx, `SELECT i.email_key,coalesce(i.payload->>'note',''),i.created_at,i.expires_at,a.created_at
 FROM accounts_go.invitation_acceptances a JOIN accounts_go.invitations i ON i.id=a.invitation_id
 WHERE a.account_id=$1 ORDER BY a.created_at,i.id`, id)
	if err != nil {
		return fmt.Errorf("read invitations: %w", err)
	}
	out.Invitations, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ExportInvite])
	if err != nil {
		return fmt.Errorf("collect invitations: %w", err)
	}
	return nil
}

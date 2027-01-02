// SPDX-License-Identifier: Elastic-2.0

// Package share is the model of sharing between accounts (decision 0005). One organization
// offers a share to an e-mail address. The other side accepts it with the link of the mail.
// Either side ends it, and only the offering side changes its level.
//
// Every method takes the acting account and the organization it acts for. It first checks that
// the account is an active member of that organization. A share of another organization is
// ErrNotFound, never ErrForbidden, so an ID tells a stranger nothing. Nothing here reads or
// changes a row of another organization, except that Accept finds an offer by its token.
//
// The endpoints are in package httpserver. The sign-in gives a request its acting account.
package share

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/calendar"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/calbridge/internal/invitation"
	"github.com/ostendorf-cloud/calbridge/internal/mail"
)

// The errors of sharing.
var (
	// ErrInvalid is the one answer for a token that is unknown, used, ended or expired, and for
	// an account that cannot accept.
	ErrInvalid = errors.New("share: invalid offer")
	// ErrNotFound is the answer for a share that does not exist for the organization, and for an
	// organization the account is not a member of.
	ErrNotFound = errors.New("share: not found")
	// ErrForbidden is the answer when the receiving side tries to change the level.
	ErrForbidden = errors.New("share: only the offering side can do this")
	// ErrOwnShare is the answer when an account accepts an offer of its own organization.
	ErrOwnShare = errors.New("share: an organization cannot accept its own offer")
	// ErrLimit is the answer when a limit stops the action. The error is a *LimitError that
	// names the limit.
	ErrLimit = errors.New("share: limit reached")
	// ErrNotify is the answer when the offer is made but its mail could not be sent. The offer
	// exists.
	ErrNotify = errors.New("share: the mail could not be sent")
	// ErrEmail is the answer for an address that is not one.
	ErrEmail = errors.New("share: not an e-mail address")
	// ErrLevel is the answer for a level that is not busy, title or details.
	ErrLevel  = errors.New("share: unknown level")
	ErrOpen   = errors.New("share: still open")
	ErrEnding = errors.New("share: copies remain")
	// ErrClosed is the answer when a level changes on a share that is ended or expired.
	ErrClosed = errors.New("share: the share is ended or the offer expired")
	ErrBound  = errors.New("share: the source is already set")
)

// The names of the limits in a LimitError.
const (
	LimitOpenOffers   = "open_offers"
	LimitAccepted     = "accepted"
	LimitOffersPerDay = "offers_per_day"
)

// LimitError is the error of a limit that stops an action. It matches ErrLimit.
type LimitError struct {
	// Limit is one of LimitOpenOffers, LimitAccepted and LimitOffersPerDay.
	Limit string
}

func (e *LimitError) Error() string { return "share: limit reached: " + e.Limit }

// Is makes errors.Is(err, ErrLimit) true.
func (e *LimitError) Is(target error) bool { return target == ErrLimit }

// Level is how much of an event the other side sees.
type Level string

// The levels.
const (
	LevelBusy    Level = "busy"
	LevelTitle   Level = "title"
	LevelDetails Level = "details"
)

// Valid reports whether the level is one of the three.
func (l Level) Valid() bool { return l == LevelBusy || l == LevelTitle || l == LevelDetails }

// State is where a share stands. A proposed offer past its time shows as expired.
type State string

// The states.
const (
	StateProposed State = "proposed"
	StateAccepted State = "accepted"
	StateEnded    State = "ended"
	StateExpired  State = "expired"
)

// Share is a share as one side sees it. It is a fixed projection: the name of the other
// organization, the level, the state and the times. The address of the offer is set for the
// offering side only.
type Share struct {
	SourceGone                 bool
	Connected, Ending, Trouble bool
	ConnectionID               *uuid.UUID
	ErrorCode                  string
	ID                         uuid.UUID
	// OfferedByMe is true for the offering side.
	OfferedByMe      bool
	Bound            bool
	SourceCalendarID *uuid.UUID
	// OtherName is the name of the other organization. It is empty until the offer is accepted.
	OtherName  string
	ToEmail    string
	Level      Level
	State      State
	ExpiresAt  time.Time
	CreatedAt  time.Time
	AcceptedAt *time.Time
	EndedAt    *time.Time
}

// Action is what an audit entry records.
type Action string

// The actions.
const (
	ActionBound        Action = "share.bound"
	ActionConnected    Action = "share.connected"
	ActionOffered      Action = "share.offered"
	ActionAccepted     Action = "share.accepted"
	ActionLevelChanged Action = "share.level_changed"
	ActionEnded        Action = "share.ended"
)

// AuditEntry is one row of the audit trail of one side.
type AuditEntry struct {
	ID          uuid.UUID
	Action      Action
	SubjectType string
	SubjectID   uuid.UUID
	At          time.Time
	// ActorAccountID is set when the actor is a member of this organization. A person on the
	// other side stays unnamed.
	ActorAccountID *uuid.UUID
	// OtherName is the name of the other organization, empty when it is not known yet.
	OtherName string
}

// Cursor is the place after the last entry of a page.
type Cursor struct {
	At time.Time
	ID uuid.UUID
}

// AuditPage is a page of audit entries, the newest first. Next is nil on the last page.
type AuditPage struct {
	Entries []AuditEntry
	Next    *Cursor
}

const (
	// DefaultAuditPage is the size of a page when the caller names none.
	DefaultAuditPage = 50
	// MaxAuditPage is the largest page.
	MaxAuditPage = 200
)

// Service offers, accepts, changes and ends shares.
type Service struct {
	Pool *pgxpool.Pool
	// Now is the clock. The default is the wall clock.
	Now func() time.Time
	// Random is the source of tokens. The default is crypto/rand.
	Random io.Reader
	// Limits are the limits and the lifetime of an offer.
	Limits config.ShareLimits
	// Mail sends the mail of an offer.
	Mail mail.Sender
	// AppURL is the address of the web app, for the link of an offer.
	AppURL string
	Footer config.OfferFooter
	// Logger gets the log lines. The default is slog.Default. A line never holds an address
	// or a token.
	Logger *slog.Logger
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

func (s *Service) logger() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

// requireMember checks that the account is an active member of the organization.
func requireMember(ctx context.Context, q *sqlcgen.Queries, orgID, accountID uuid.UUID) error {
	ok, err := q.IsActiveMember(ctx, sqlcgen.IsActiveMemberParams{OrganizationID: orgID, AccountID: accountID})
	if err != nil {
		return fmt.Errorf("check membership: %w", err)
	}
	if !ok {
		return ErrNotFound
	}
	return nil
}

func newID() (uuid.UUID, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.Nil, fmt.Errorf("make id: %w", err)
	}
	return id, nil
}

// audit writes the entry of a share action once for each side. The other side is nil while the
// offer has no receiving side.
func audit(ctx context.Context, q *sqlcgen.Queries, now time.Time, actor uuid.UUID, action Action, shareID, side uuid.UUID, other *uuid.UUID) error {
	write := func(org uuid.UUID, otherOrg *uuid.UUID) error {
		id, err := newID()
		if err != nil {
			return err
		}
		if err := q.InsertAuditEvent(ctx, sqlcgen.InsertAuditEventParams{
			ID: id, OrganizationID: org, ActorAccountID: &actor, Action: string(action),
			SubjectType: "share", SubjectID: shareID, OtherOrganizationID: otherOrg, At: now,
		}); err != nil {
			return fmt.Errorf("write audit entry: %w", err)
		}
		return nil
	}
	if err := write(side, other); err != nil {
		return err
	}
	if other != nil {
		return write(*other, &side)
	}
	return nil
}

func stateOf(state string, expiresAt, now time.Time) State {
	if State(state) == StateProposed && !now.Before(expiresAt) {
		return StateExpired
	}
	return State(state)
}

func project(r sqlcgen.GetShareForOrganizationRow, now time.Time) Share {
	var source *uuid.UUID
	if r.IsOfferingSide {
		source = r.SourceCalendarID
	}
	var connection *uuid.UUID
	if id, err := uuid.Parse(r.LinkedID); err == nil {
		connection = &id
	}
	code := r.SyncStatus
	if code == "ok" || code == "trouble" {
		code = ""
	}
	out := Share{
		Connected: r.SyncStatus != "", Ending: r.SyncStatus != "" && State(r.State) == StateEnded, Trouble: r.SyncStatus != "" && r.SyncStatus != "ok",
		ConnectionID: connection, ErrorCode: code,
		Bound: r.SourceCalendarID != nil, SourceCalendarID: source,
		ID: r.ID, OfferedByMe: r.IsOfferingSide, OtherName: r.OtherName, ToEmail: r.ToEmail,
		Level: Level(r.Level), State: stateOf(r.State, r.ExpiresAt, now), ExpiresAt: r.ExpiresAt,
		CreatedAt: r.CreatedAt, AcceptedAt: r.AcceptedAt, EndedAt: r.EndedAt,
	}
	if out.State == StateProposed || out.State == StateAccepted {
		out.SourceGone = r.SourceGone
		if r.SourceGone || r.TargetGone {
			out.Trouble = true
			out.ErrorCode = "calendar_gone"
		}
	}
	return out
}

func (s *Service) view(ctx context.Context, q *sqlcgen.Queries, orgID, shareID uuid.UUID, now time.Time) (Share, error) {
	row, err := q.GetShareForOrganization(ctx, sqlcgen.GetShareForOrganizationParams{OrganizationID: orgID, ID: shareID})
	if err != nil {
		return Share{}, fmt.Errorf("read share: %w", err)
	}
	return project(row, now), nil
}

// Offer makes an offer from the organization to an e-mail address and sends the mail with the
// link. The answer is the same whether the address has an account or not.
//
// A failed mail gives ErrNotify together with the offer, which exists. The address is not
// checked against any account.
func (s *Service) Offer(ctx context.Context, actor, fromOrg uuid.UUID, email string, level Level) (Share, error) {
	return s.OfferSource(ctx, actor, fromOrg, email, level, nil)
}

// OfferSource optionally binds a tracked calendar in the offer transaction.
func (s *Service) OfferSource(ctx context.Context, actor, fromOrg uuid.UUID, email string, level Level, source *uuid.UUID) (Share, error) {
	email, emailErr := invitation.NormalizeEmail(email)
	token, hash, err := invitation.NewToken(s.random())
	if err != nil {
		return Share{}, err
	}
	id, err := newID()
	if err != nil {
		return Share{}, err
	}
	now := s.now()
	expiresAt := now.Add(s.Limits.OfferTTL)

	var created Share
	var calendarName string
	err = db.InOrgTx(ctx, s.Pool, fromOrg, func(q *sqlcgen.Queries) error {
		// The lock comes first, so two offers of one organization count one after the other.
		if _, err := q.LockOrganization(ctx, fromOrg); err != nil {
			if db.IsNoRows(err) {
				return ErrNotFound
			}
			return fmt.Errorf("lock organization: %w", err)
		}
		// A stranger gets ErrNotFound before any check of the input.
		if err := requireMember(ctx, q, fromOrg, actor); err != nil {
			return err
		}
		if emailErr != nil {
			return ErrEmail
		}
		if !level.Valid() {
			return ErrLevel
		}
		if err := s.checkOfferLimits(ctx, q, fromOrg, now); err != nil {
			return err
		}
		if _, err := q.InsertShare(ctx, sqlcgen.InsertShareParams{
			ID: id, OrganizationID: fromOrg, ToEmail: email, Level: string(level), TokenHash: hash,
			ExpiresAt: expiresAt, AccountID: actor, Now: now,
		}); err != nil {
			return fmt.Errorf("insert share: %w", err)
		}
		if err := audit(ctx, q, now, actor, ActionOffered, id, fromOrg, nil); err != nil {
			return err
		}
		if source != nil {
			var bindErr error
			calendarName, bindErr = bind(ctx, q, now, actor, fromOrg, id, source, nil)
			if bindErr != nil {
				return bindErr
			}
		}
		created, err = s.view(ctx, q, fromOrg, id, now)
		return err
	})
	if err != nil {
		return Share{}, err
	}

	if err := s.notifyOffer(ctx, actor, fromOrg, created, token, calendarName); err != nil {
		if errors.Is(err, ErrNotFound) {
			return Share{}, err
		}
		s.logger().WarnContext(ctx, "share offer mail failed", "share_id", created.ID)
		return created, ErrNotify
	}
	return created, nil
}

func (s *Service) checkOfferLimits(ctx context.Context, q *sqlcgen.Queries, orgID uuid.UUID, now time.Time) error {
	open, err := q.CountOpenOffers(ctx, sqlcgen.CountOpenOffersParams{OrganizationID: orgID, Now: now})
	if err != nil {
		return fmt.Errorf("count open offers: %w", err)
	}
	if open >= int64(s.Limits.MaxOpenOffers) {
		return &LimitError{Limit: LimitOpenOffers}
	}
	accepted, err := q.CountAcceptedShares(ctx, orgID)
	if err != nil {
		return fmt.Errorf("count accepted shares: %w", err)
	}
	if accepted >= int64(s.Limits.MaxAccepted) {
		return &LimitError{Limit: LimitAccepted}
	}
	sent, err := q.CountOffersSince(ctx, sqlcgen.CountOffersSinceParams{OrganizationID: orgID, Since: now.Add(-24 * time.Hour)})
	if err != nil {
		return fmt.Errorf("count offers of the day: %w", err)
	}
	if sent >= int64(s.Limits.MaxOffersPerDay) {
		return &LimitError{Limit: LimitOffersPerDay}
	}
	return nil
}

// Accept accepts the offer behind a token for the personal organization of the acting account.
// A token that is unknown, used, ended or expired, and an account that is not active, give
// ErrInvalid. An offer of the account's own organization is ErrOwnShare.
func (s *Service) Accept(ctx context.Context, actor uuid.UUID, token string) (Share, error) {
	hash, err := invitation.ParseToken(token)
	if err != nil {
		return Share{}, ErrInvalid
	}
	now := s.now()
	var accepted Share
	err = db.InPgxTx(ctx, s.Pool, func(tx pgx.Tx) error {
		q := sqlcgen.New(tx)
		account, err := q.GetAccount(ctx, actor)
		if db.IsNoRows(err) || (err == nil && account.State != "active") {
			return ErrInvalid
		}
		if err != nil {
			return fmt.Errorf("read account: %w", err)
		}
		org, err := q.GetPersonalOrganizationOfAccount(ctx, actor)
		if db.IsNoRows(err) {
			return ErrInvalid
		}
		if err != nil {
			return fmt.Errorf("read organization: %w", err)
		}
		// The organization is known only now. The policies need it from here on.
		if err := db.SetOrganization(ctx, tx, org.ID); err != nil {
			return err
		}
		if _, err := q.LockOrganization(ctx, org.ID); err != nil {
			return fmt.Errorf("lock organization: %w", err)
		}
		if err := requireMember(ctx, q, org.ID, actor); err != nil {
			if !errors.Is(err, ErrNotFound) {
				return err
			}
			return ErrInvalid
		}
		offer, err := q.LockShareByTokenHash(ctx, hash)
		if db.IsNoRows(err) {
			return ErrInvalid
		}
		if err != nil {
			return fmt.Errorf("lock share: %w", err)
		}
		now = s.now()
		if State(offer.State) != StateProposed || !now.Before(offer.ExpiresAt) {
			return ErrInvalid
		}
		if offer.FromOrganizationID == org.ID {
			return ErrOwnShare
		}
		count, err := q.CountAcceptedShares(ctx, org.ID)
		if err != nil {
			return fmt.Errorf("count accepted shares: %w", err)
		}
		if count >= int64(s.Limits.MaxAccepted) {
			return &LimitError{Limit: LimitAccepted}
		}
		if err := q.AcceptShare(ctx, sqlcgen.AcceptShareParams{AccountID: actor, Now: now, ID: offer.ID}); err != nil {
			return fmt.Errorf("accept share: %w", err)
		}
		from := offer.FromOrganizationID
		if err := audit(ctx, q, now, actor, ActionAccepted, offer.ID, from, &org.ID); err != nil {
			return err
		}
		accepted, err = s.view(ctx, q, org.ID, offer.ID, now)
		return err
	})
	if err != nil {
		return Share{}, err
	}
	return accepted, nil
}

// ChangeLevel sets the level of a share. Only the offering side can. The receiving side gets
// ErrForbidden, a stranger gets ErrNotFound. An unchanged level does nothing and writes no
// audit entry.
func (s *Service) ChangeLevel(ctx context.Context, actor, orgID, shareID uuid.UUID, level Level) (Share, error) {
	return s.Change(ctx, actor, orgID, shareID, &level, nil)
}

func bind(ctx context.Context, q *sqlcgen.Queries, now time.Time, actor, org, id uuid.UUID, source, to *uuid.UUID) (string, error) {
	row, err := q.GetCalendarForConnection(ctx, sqlcgen.GetCalendarForConnectionParams{ID: *source, OrganizationID: org})
	if db.IsNoRows(err) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if row.GoneAt != nil {
		return "", calendar.ErrGone
	}
	n, err := q.BindShare(ctx, sqlcgen.BindShareParams{ID: id, OrganizationID: org, SourceCalendarID: source, Now: now})
	if err != nil {
		return "", fmt.Errorf("bind source: %w", err)
	}
	if n == 0 {
		return "", ErrNotFound
	}
	return row.DisplayName, audit(ctx, q, now, actor, ActionBound, id, org, to)
}

// Change binds the source once and changes the level under the same lock.
func (s *Service) Change(ctx context.Context, actor, orgID, shareID uuid.UUID, level *Level, source *uuid.UUID) (Share, error) {
	now := s.now()
	var out Share
	err := db.InOrgTx(ctx, s.Pool, orgID, func(q *sqlcgen.Queries) error {
		if _, err := q.LockOrganization(ctx, orgID); err != nil {
			if db.IsNoRows(err) {
				return ErrNotFound
			}
			return err
		}
		if err := requireMember(ctx, q, orgID, actor); err != nil {
			return err
		}
		if (level == nil && source == nil) || (level != nil && !level.Valid()) {
			return ErrLevel
		}
		row, err := q.LockShareForOrganization(ctx, sqlcgen.LockShareForOrganizationParams{ID: shareID, OrganizationID: orgID})
		if db.IsNoRows(err) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock share: %w", err)
		}
		if row.FromOrganizationID != orgID {
			return ErrForbidden
		}
		now = s.now()
		if st := stateOf(row.State, row.ExpiresAt, now); st == StateEnded || st == StateExpired {
			return ErrClosed
		}
		if source != nil {
			if row.SourceCalendarID != nil {
				return ErrBound
			}
			if _, err := bind(ctx, q, now, actor, orgID, shareID, source, row.ToOrganizationID); err != nil {
				return err
			}
		}
		if level != nil && Level(row.Level) != *level {
			if _, err := q.UpdateShareLevel(ctx, sqlcgen.UpdateShareLevelParams{
				Level: string(*level), Now: now, ID: shareID, OrganizationID: orgID,
			}); err != nil {
				return fmt.Errorf("update level: %w", err)
			}
			if err := q.ApplyShare(ctx, sqlcgen.ApplyShareParams{ID: shareID, OrganizationID: orgID}); err != nil {
				return err
			}
			if err := audit(ctx, q, now, actor, ActionLevelChanged, shareID, orgID, row.ToOrganizationID); err != nil {
				return err
			}
		}
		out, err = s.view(ctx, q, orgID, shareID, now)
		return err
	})
	if err != nil {
		return Share{}, err
	}
	return out, nil
}

// End ends a share. Either side can. Ending an ended share succeeds and changes nothing. A
// proposed offer has no receiving side yet, so only the offering side can withdraw it.
func (s *Service) End(ctx context.Context, actor, orgID, shareID uuid.UUID) error {
	now := s.now()
	return db.InOrgTx(ctx, s.Pool, orgID, func(q *sqlcgen.Queries) error {
		if _, err := q.LockOrganization(ctx, orgID); err != nil {
			if db.IsNoRows(err) {
				return ErrNotFound
			}
			return err
		}
		if err := requireMember(ctx, q, orgID, actor); err != nil {
			return err
		}
		row, err := q.LockShareForOrganization(ctx, sqlcgen.LockShareForOrganizationParams{ID: shareID, OrganizationID: orgID})
		if db.IsNoRows(err) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock share: %w", err)
		}
		if State(row.State) == StateEnded {
			return nil
		}
		return endLocked(ctx, q, now, actor, orgID, shareID, row.FromOrganizationID, row.ToOrganizationID)
	})
}

// Retention is the period after closure enforced by purge_shares.
const Retention = 90 * 24 * time.Hour

// Purge removes closed shares that have reached their retention limit.
func (s *Service) Purge(ctx context.Context) (int, error) {
	n, err := sqlcgen.New(s.Pool).PurgeShares(ctx)
	if err != nil {
		return 0, fmt.Errorf("purge shares: %w", err)
	}
	return int(n), nil
}

// Hide removes a closed entry from this organization's list only.
func (s *Service) Hide(ctx context.Context, actor, orgID, shareID uuid.UUID) error {
	return s.hide(ctx, actor, orgID, &shareID)
}

// HideAll skips open shares and entries awaiting cleanup.
func (s *Service) HideAll(ctx context.Context, actor, orgID uuid.UUID) error {
	return s.hide(ctx, actor, orgID, nil)
}

func (s *Service) hide(ctx context.Context, actor, orgID uuid.UUID, id *uuid.UUID) error {
	now := s.now()
	return db.InOrgTx(ctx, s.Pool, orgID, func(q *sqlcgen.Queries) error {
		if _, err := q.LockOrganization(ctx, orgID); err != nil {
			if db.IsNoRows(err) {
				return ErrNotFound
			}
			return err
		}
		if err := requireMember(ctx, q, orgID, actor); err != nil {
			return err
		}
		if id != nil {
			row, err := q.LockShareForOrganization(ctx, sqlcgen.LockShareForOrganizationParams{ID: *id, OrganizationID: orgID})
			if db.IsNoRows(err) {
				return ErrNotFound
			}
			if err != nil {
				return fmt.Errorf("lock share: %w", err)
			}
			switch stateOf(row.State, row.ExpiresAt, now) {
			case StateEnded:
				if row.SourceCalendarID != nil {
					return ErrEnding
				}
			case StateExpired:
			// An unaccepted offer has no copies.
			case StateProposed, StateAccepted:
				return ErrOpen
			}
		}
		if _, err := q.HideShares(ctx, sqlcgen.HideSharesParams{OrganizationID: orgID, Now: now, ID: id}); err != nil {
			return fmt.Errorf("hide shares: %w", err)
		}
		return nil
	})
}

// endLocked ends a share that the caller holds locked and that is not ended yet, and writes the
// audit entry for both sides. orgID is the side that ends it.
func endLocked(ctx context.Context, q *sqlcgen.Queries, now time.Time, actor, orgID, shareID, from uuid.UUID, to *uuid.UUID) error {
	if _, err := q.EndShare(ctx, sqlcgen.EndShareParams{Now: now, AccountID: &actor, ID: shareID, OrganizationID: orgID}); err != nil {
		return fmt.Errorf("end share: %w", err)
	}
	if err := q.ApplyShare(ctx, sqlcgen.ApplyShareParams{ID: shareID, OrganizationID: orgID}); err != nil {
		return err
	}
	// The side that ends is the one named first. The other side is the one that is known.
	other := to
	side := orgID
	if from != orgID {
		other = &from
		side = *to
	}
	return audit(ctx, q, now, actor, ActionEnded, shareID, side, other)
}

// EndAll ends every share of the organization that is not ended yet, offers that nobody accepted
// included, as the actor and inside the transaction of q. It locks the shares first. Each share
// gets the audit entries that End writes, for both sides. It returns the number of shares it
// ended. It does not check membership: the caller is the deletion of the account.
func EndAll(ctx context.Context, q *sqlcgen.Queries, now time.Time, actor, orgID uuid.UUID) (int, error) {
	rows, err := q.LockOpenSharesForOrganization(ctx, orgID)
	if err != nil {
		return 0, fmt.Errorf("lock open shares: %w", err)
	}
	for _, r := range rows {
		if err := endLocked(ctx, q, now, actor, orgID, r.ID, r.FromOrganizationID, r.ToOrganizationID); err != nil {
			return 0, err
		}
	}
	return len(rows), nil
}

// Page is a page of shares, the newest first. Next is nil on the last page.
type Page struct {
	Shares []Share
	Next   *Cursor
}

// List returns one page of the shares of the organization, the newest first, as the organization
// sees them. A nil cursor starts at the newest share. A limit of zero means DefaultAuditPage.
func (s *Service) List(ctx context.Context, actor, orgID uuid.UUID, cursor *Cursor, limit int) (Page, error) {
	if limit <= 0 {
		limit = DefaultAuditPage
	}
	limit = min(limit, MaxAuditPage)
	params := sqlcgen.ListSharesForOrganizationPageParams{OrganizationID: orgID, RowLimit: int32(limit + 1)} //nolint:gosec // The limit is at most MaxAuditPage + 1.
	if cursor != nil {
		params.CursorAt, params.CursorID = &cursor.At, &cursor.ID
	}
	var rows []sqlcgen.ListSharesForOrganizationPageRow
	err := db.InOrgTx(ctx, s.Pool, orgID, func(q *sqlcgen.Queries) error {
		if err := requireMember(ctx, q, orgID, actor); err != nil {
			return err
		}
		var err error
		rows, err = q.ListSharesForOrganizationPage(ctx, params)
		if err != nil {
			return fmt.Errorf("list shares: %w", err)
		}
		return nil
	})
	if err != nil {
		return Page{}, err
	}
	now := s.now()
	page := Page{Shares: make([]Share, 0, min(len(rows), limit))}
	for i, r := range rows {
		if i == limit {
			last := page.Shares[limit-1]
			page.Next = &Cursor{At: last.CreatedAt, ID: last.ID}
			break
		}
		page.Shares = append(page.Shares, project(sqlcgen.GetShareForOrganizationRow(r), now))
	}
	return page, nil
}

// Audit returns one page of the audit entries of the organization, the newest first. Only the
// entries of this organization show. A nil cursor starts at the newest entry. A limit of zero
// means DefaultAuditPage.
func (s *Service) Audit(ctx context.Context, actor, orgID uuid.UUID, cursor *Cursor, limit int) (AuditPage, error) {
	if limit <= 0 {
		limit = DefaultAuditPage
	}
	limit = min(limit, MaxAuditPage)
	params := sqlcgen.ListAuditEventsForOrganizationParams{OrganizationID: orgID, RowLimit: int32(limit + 1)} //nolint:gosec // The limit is at most MaxAuditPage + 1.
	if cursor != nil {
		params.CursorAt, params.CursorID = &cursor.At, &cursor.ID
	}
	var rows []sqlcgen.ListAuditEventsForOrganizationRow
	err := db.InOrgTx(ctx, s.Pool, orgID, func(q *sqlcgen.Queries) error {
		if err := requireMember(ctx, q, orgID, actor); err != nil {
			return err
		}
		var err error
		rows, err = q.ListAuditEventsForOrganization(ctx, params)
		if err != nil {
			return fmt.Errorf("list audit entries: %w", err)
		}
		return nil
	})
	if err != nil {
		return AuditPage{}, err
	}
	page := AuditPage{Entries: make([]AuditEntry, 0, min(len(rows), limit))}
	for i, r := range rows {
		if i == limit {
			last := page.Entries[limit-1]
			page.Next = &Cursor{At: last.At, ID: last.ID}
			break
		}
		page.Entries = append(page.Entries, AuditEntry{
			ID: r.ID, Action: Action(r.Action), SubjectType: r.SubjectType, SubjectID: r.SubjectID,
			At: r.At, ActorAccountID: r.ActorAccountID, OtherName: r.OtherName,
		})
	}
	return page, nil
}

// AuditConnection records the receiver's choice on both sides.
func AuditConnection(ctx context.Context, q *sqlcgen.Queries, now time.Time, actor, receiver, owner, id uuid.UUID) error {
	return audit(ctx, q, now, actor, ActionConnected, id, receiver, &owner)
}

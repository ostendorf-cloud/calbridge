// SPDX-License-Identifier: Elastic-2.0

// Package calendar stores the connected provider accounts (grants), their calendars and the
// sync state of decision 0001. A credential and a sync token are sealed with the keyring
// before they reach the database, with the organization, the row and the purpose as
// associated data, so a ciphertext does not open in another row.
//
// A decrypted credential reaches a caller in two ways: through Work, the view of one claimed
// grant that the poller gets inside a transaction, and through Credential and RefreshCredential,
// which the sync engine uses outside a claim. RefreshCredential locks the grant, so the poller
// and the engine never renew one credential at the same time. Nothing here stores event content.
package calendar

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/calbridge/internal/secretbox"
)

// The states of a grant.
const (
	StatusOK             = "ok"
	StatusNeedsAttention = "needs_attention"
)

// The bounds of the read interval of a grant.
const (
	MinPollInterval = 5 * time.Minute
	MaxPollInterval = 24 * time.Hour
)

// ReasonCredentialUnreadable is the status reason of a grant whose credential does not open:
// its key is gone or the row was changed. The other reasons are the codes of the connector.
const ReasonCredentialUnreadable = "credential_unreadable" //nolint:gosec // A status code, not a credential.

// foreignKeyViolation is the SQLSTATE of a foreign key that stops a delete.
const foreignKeyViolation = "23503"

// The errors of the store.
var (
	// ErrNotFound is the answer for a grant that does not exist for the organization.
	ErrNotFound = errors.New("calendar: not found")
	// ErrCredentialUnreadable means the credential of a grant does not open.
	ErrCredentialUnreadable = errors.New("calendar: the credential cannot be read")
	// ErrAccountMismatch means a new credential belongs to another provider account than the grant.
	ErrAccountMismatch = errors.New("calendar: the credential belongs to another account")
	// ErrInterval means a read interval outside MinPollInterval and MaxPollInterval.
	ErrInterval = errors.New("calendar: the interval is out of range")
	// ErrGrantNeedsAttention means the person has to connect the grant again.
	ErrGrantNeedsAttention = errors.New("calendar: the grant needs attention")
	ErrGone                = errors.New("calendar: no longer available")
	// ErrInUse means a connection uses the calendar, or a calendar of the grant.
	ErrInUse = errors.New("calendar: a connection uses it")
)

// Store is the database side of the connected accounts.
type Store struct {
	Pool *pgxpool.Pool
	Keys *secretbox.Keyring
	// Now is the clock. The default is time.Now.
	Now func() time.Time
	// Random is the source of the tokens of a connect. The default is the system source.
	Random io.Reader
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// credentialDoc is what is sealed for a grant. It is built here only: config.Secret marshals as
// [redacted], so the tokens are plain strings in this one place.
type credentialDoc struct {
	Username     string    `json:"username,omitempty"`
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	Expiry       time.Time `json:"expiry"`
	Scopes       []string  `json:"scopes"`
}

// cursorDoc is what is sealed for a calendar: the whole cursor, so a window that rolled is seen
// after a restart.
type cursorDoc struct {
	WindowStart time.Time `json:"window_start"`
	WindowEnd   time.Time `json:"window_end"`
	Token       string    `json:"token"`
}

func (s *Store) sealCredential(org, grant uuid.UUID, cred connector.Credential) (ciphertext, nonce []byte, keyID string, err error) {
	doc, err := json.Marshal(credentialDoc{
		Username:     cred.Username,
		AccessToken:  cred.AccessToken.Reveal(),
		RefreshToken: cred.RefreshToken.Reveal(),
		Expiry:       cred.Expiry.UTC(),
		Scopes:       scopesOrEmpty(cred.Scopes),
	})
	if err != nil {
		return nil, nil, "", fmt.Errorf("encode the credential: %w", err)
	}
	ciphertext, nonce, keyID = s.Keys.Seal(doc, secretbox.AAD(org, grant, secretbox.PurposeCredential))
	return ciphertext, nonce, keyID, nil
}

func (s *Store) openCredential(row sqlcgen.CalendarGrant) (connector.Credential, error) {
	doc, err := s.Keys.Open(row.CredentialCiphertext, row.CredentialNonce, row.CredentialKeyID,
		secretbox.AAD(row.OrganizationID, row.ID, secretbox.PurposeCredential))
	if err != nil {
		return connector.Credential{}, ErrCredentialUnreadable
	}
	var c credentialDoc
	if json.Unmarshal(doc, &c) != nil {
		return connector.Credential{}, ErrCredentialUnreadable
	}
	return connector.Credential{
		Username:     c.Username,
		AccessToken:  config.Secret(c.AccessToken),
		RefreshToken: config.Secret(c.RefreshToken),
		Expiry:       c.Expiry,
		Scopes:       c.Scopes,
	}, nil
}

func (s *Store) sealCursor(org, calendar uuid.UUID, c connector.Cursor) (ciphertext, nonce []byte, keyID string, err error) {
	doc, err := json.Marshal(cursorDoc{WindowStart: c.Window.Start.UTC(), WindowEnd: c.Window.End.UTC(), Token: c.Token})
	if err != nil {
		return nil, nil, "", fmt.Errorf("encode the cursor: %w", err)
	}
	ciphertext, nonce, keyID = s.Keys.Seal(doc, secretbox.AAD(org, calendar, secretbox.PurposeSyncToken))
	return ciphertext, nonce, keyID, nil
}

// openCursor returns nil when there is no token or it does not open. The calendar then gets a
// full pass, which makes a new one.
func (s *Store) openCursor(org, calendar uuid.UUID, ciphertext, nonce []byte, keyID *string) *connector.Cursor {
	if len(ciphertext) == 0 || keyID == nil {
		return nil
	}
	doc, err := s.Keys.Open(ciphertext, nonce, *keyID, secretbox.AAD(org, calendar, secretbox.PurposeSyncToken))
	if err != nil {
		return nil
	}
	var c cursorDoc
	if json.Unmarshal(doc, &c) != nil || c.Token == "" {
		return nil
	}
	return &connector.Cursor{Window: connector.Window{Start: c.WindowStart, End: c.WindowEnd}, Token: c.Token}
}

func scopesOrEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// CreateGrant stores a connected provider account for an organization, with its credential
// sealed. The later connect flow calls it. A known account of the organization gets the new
// credential and is ok again: that is how a person who has to reauthorize connects again.
func (s *Store) CreateGrant(ctx context.Context, org, account uuid.UUID, provider string, acc connector.Account, cred connector.Credential) (uuid.UUID, error) {
	return s.CreateGrantWith(ctx, org, account, provider, acc, cred, GrantOptions{})
}

// GrantOptions are the optional settings of a new connect.
type GrantOptions struct {
	// PollInterval is the read interval. Zero means none: a new grant takes DefaultPollInterval
	// and a known one keeps its own.
	PollInterval time.Duration
	// DefaultPollInterval is the interval of a new grant when PollInterval is zero. Zero means
	// the interval of the server.
	DefaultPollInterval time.Duration
}

// pollSeconds returns the interval in seconds, or nil for none. A value out of range is an error.
func pollSeconds(d time.Duration) (*int32, error) {
	if d == 0 {
		return nil, nil //nolint:nilnil // No interval is a valid answer.
	}
	if d < MinPollInterval || d > MaxPollInterval {
		return nil, ErrInterval
	}
	n := int32(d / time.Second) //nolint:gosec // Between 300 and 86400.
	return &n, nil
}

// CreateGrantWith is CreateGrant with options.
func (s *Store) CreateGrantWith(ctx context.Context, org, account uuid.UUID, provider string, acc connector.Account, cred connector.Credential, opts GrantOptions) (uuid.UUID, error) {
	explicit, err := pollSeconds(opts.PollInterval)
	if err != nil {
		return uuid.Nil, err
	}
	fallback, err := pollSeconds(opts.DefaultPollInterval)
	if err != nil {
		return uuid.Nil, err
	}
	if acc.ID == "" {
		return uuid.Nil, errors.New("calendar: the account has no ID")
	}
	var id uuid.UUID
	// Two connects of one account at once: the loser sees the unique violation and goes the
	// update way.
	for range 2 {
		id, err = s.createGrant(ctx, org, account, provider, acc, cred, explicit, fallback)
		if !db.IsUniqueViolation(err, "calendar_grants_account_key") {
			break
		}
	}
	return id, err
}

func (s *Store) createGrant(ctx context.Context, org, account uuid.UUID, provider string, acc connector.Account, cred connector.Credential, explicit, fallback *int32) (uuid.UUID, error) {
	var id uuid.UUID
	err := db.InOrgTx(ctx, s.Pool, org, func(q *sqlcgen.Queries) error {
		now := s.now()
		by := &account
		existing, err := q.FindGrantByAccount(ctx, sqlcgen.FindGrantByAccountParams{
			OrganizationID: org, Provider: provider, ProviderAccountID: acc.ID,
		})
		known := err == nil
		if err != nil && !db.IsNoRows(err) {
			return fmt.Errorf("look for the grant: %w", err)
		}
		if known {
			id = existing
		} else if id, err = uuid.NewV7(); err != nil {
			return fmt.Errorf("make a grant ID: %w", err)
		}
		ciphertext, nonce, keyID, err := s.sealCredential(org, id, cred)
		if err != nil {
			return err
		}
		if known {
			if err := q.ReconnectGrant(ctx, sqlcgen.ReconnectGrantParams{
				ID: id, OrganizationID: org, ConnectedByAccountID: by, ProviderEmail: acc.Email,
				Scopes: scopesOrEmpty(cred.Scopes), CredentialCiphertext: ciphertext, CredentialNonce: nonce,
				CredentialKeyID: keyID, Now: now, PollIntervalSeconds: explicit,
			}); err != nil {
				return fmt.Errorf("update the grant: %w", err)
			}
			return nil
		}
		interval := explicit
		if interval == nil {
			interval = fallback
		}
		if err := q.InsertGrant(ctx, sqlcgen.InsertGrantParams{
			ID: id, OrganizationID: org, ConnectedByAccountID: by, Provider: provider,
			ProviderAccountID: acc.ID, ProviderEmail: acc.Email, Scopes: scopesOrEmpty(cred.Scopes),
			CredentialCiphertext: ciphertext, CredentialNonce: nonce, CredentialKeyID: keyID, Now: now,
			PollIntervalSeconds: interval,
		}); err != nil {
			return fmt.Errorf("insert the grant: %w", err)
		}
		return nil
	})
	if err != nil {
		return uuid.Nil, err
	}
	return id, nil
}

// Grant is a grant without its secrets.
type Grant struct {
	ID                uuid.UUID
	OrganizationID    uuid.UUID
	Provider          string
	ProviderAccountID string
	Email             string
	Scopes            []string
	Status            string
	// StatusReason is a code, empty when the grant is ok.
	StatusReason string
	// CredentialKeyID names the key that sealed the credential.
	CredentialKeyID string
	// PollInterval is the read interval of the grant. Zero means the interval of the server.
	PollInterval time.Duration
}

func grantOf(row sqlcgen.CalendarGrant) Grant {
	g := Grant{
		ID: row.ID, OrganizationID: row.OrganizationID, Provider: row.Provider,
		ProviderAccountID: row.ProviderAccountID, Email: row.ProviderEmail, Scopes: row.Scopes,
		Status: row.Status, CredentialKeyID: row.CredentialKeyID,
	}
	if row.StatusReason != nil {
		g.StatusReason = *row.StatusReason
	}
	if row.PollIntervalSeconds != nil {
		g.PollInterval = time.Duration(*row.PollIntervalSeconds) * time.Second
	}
	return g
}

// GetGrant returns a grant of the organization. A grant of another organization is ErrNotFound.
func (s *Store) GetGrant(ctx context.Context, org, id uuid.UUID) (Grant, error) {
	var row sqlcgen.CalendarGrant
	err := db.InOrgTx(ctx, s.Pool, org, func(q *sqlcgen.Queries) error {
		var err error
		row, err = q.GetGrant(ctx, sqlcgen.GetGrantParams{ID: id, OrganizationID: org})
		return err
	})
	if db.IsNoRows(err) {
		return Grant{}, ErrNotFound
	}
	if err != nil {
		return Grant{}, fmt.Errorf("read the grant: %w", err)
	}
	return grantOf(row), nil
}

// Credential opens the credential of a grant of the organization, outside a claim. The sync
// engine reads it for each pass. It returns ErrNotFound for a grant that does not exist for the
// organization, ErrGrantNeedsAttention for a grant the person has to connect again and
// ErrCredentialUnreadable when the credential does not open.
func (s *Store) Credential(ctx context.Context, org, grantID uuid.UUID) (connector.Credential, error) {
	var row sqlcgen.CalendarGrant
	err := db.InOrgTx(ctx, s.Pool, org, func(q *sqlcgen.Queries) error {
		var err error
		row, err = q.GetGrant(ctx, sqlcgen.GetGrantParams{ID: grantID, OrganizationID: org})
		return err
	})
	if db.IsNoRows(err) {
		return connector.Credential{}, ErrNotFound
	}
	if err != nil {
		return connector.Credential{}, fmt.Errorf("read the grant: %w", err)
	}
	if row.Status == StatusNeedsAttention {
		return connector.Credential{}, ErrGrantNeedsAttention
	}
	return s.openCredential(row)
}

// RefreshCredential renews the credential of a grant with refresh, and stores the result sealed
// with the current key. It reads the grant FOR UPDATE, so it waits while the poller holds the
// grant, and then both never renew at once: a provider may rotate the refresh token, and the
// second renewal would use one that is gone. When the stored access token is not the one of
// stale, someone renewed already: the stored credential is returned and refresh is not called.
// A CodeReauthorize from refresh sets the grant to needs_attention and is returned.
func (s *Store) RefreshCredential(ctx context.Context, org, grantID uuid.UUID, stale connector.Credential,
	refresh func(context.Context, connector.Credential) (connector.Credential, error),
) (connector.Credential, error) {
	var out connector.Credential
	// A failed refresh with CodeReauthorize still has to store the status, so the transaction
	// commits and the error is returned after it.
	var refreshErr error
	err := db.InOrgTx(ctx, s.Pool, org, func(q *sqlcgen.Queries) error {
		row, err := q.GetGrantForUpdate(ctx, sqlcgen.GetGrantForUpdateParams{ID: grantID, OrganizationID: org})
		if db.IsNoRows(err) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read the grant: %w", err)
		}
		if row.Status == StatusNeedsAttention {
			return ErrGrantNeedsAttention
		}
		stored, err := s.openCredential(row)
		if err != nil {
			return err
		}
		if stored.AccessToken.Reveal() != stale.AccessToken.Reveal() {
			out = stored
			return nil
		}
		fresh, err := refresh(ctx, stored)
		if err != nil {
			if connector.CodeOf(err) != connector.CodeReauthorize {
				return err
			}
			reason := string(connector.CodeReauthorize)
			if err := q.SetGrantStatus(ctx, sqlcgen.SetGrantStatusParams{
				ID: grantID, OrganizationID: org, Status: StatusNeedsAttention, StatusReason: &reason, Now: s.now(),
			}); err != nil {
				return fmt.Errorf("set the status of the grant: %w", err)
			}
			refreshErr = err
			return nil
		}
		if _, err := s.saveCredential(ctx, q, row, fresh); err != nil {
			return err
		}
		out = fresh
		return nil
	})
	if err != nil {
		return connector.Credential{}, err
	}
	if refreshErr != nil {
		return connector.Credential{}, refreshErr
	}
	return out, nil
}

// ClaimOptions say which grant is next.
type ClaimOptions struct {
	// Providers are the providers that are on. A grant of another provider is not claimed.
	Providers []string
	// Skip are grants this round has handled already.
	Skip []uuid.UUID
	// DueBefore: a tracked calendar read before this time is due.
	DueBefore time.Time
	// Now and Slack decide the grants with an interval of their own: a calendar is due when it
	// was read that interval before Now plus Slack.
	Now   time.Time
	Slack time.Duration
}

func slackSeconds(d time.Duration) int32 {
	return int32(min(max(d, 0)/time.Second, 1<<30)) //nolint:gosec // Bounded on the line.
}

// Claim locks the next due grant and calls fn with it inside one transaction. Another replica
// skips a locked grant, so no grant is passed twice at once. The transaction commits when fn
// returns nil and rolls back otherwise. It returns the ID of the grant, and false when no grant
// is due.
func (s *Store) Claim(ctx context.Context, opts ClaimOptions, fn func(ctx context.Context, w *Work) error) (uuid.UUID, bool, error) {
	return s.claim(ctx, opts.Skip, fn, func(ctx context.Context, q *sqlcgen.Queries, skip []uuid.UUID) (sqlcgen.CalendarGrant, error) {
		return q.ClaimDueGrant(ctx, sqlcgen.ClaimDueGrantParams{
			Providers: opts.Providers, Skip: skip, DueBefore: opts.DueBefore, Now: opts.Now, SlackSeconds: slackSeconds(opts.Slack),
		})
	}, func(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.CalendarGrant) (bool, error) {
		// Another replica may have read the grant between the claim and the lock.
		return q.GrantIsDue(ctx, sqlcgen.GrantIsDueParams{
			ID: row.ID, OrganizationID: row.OrganizationID, DueBefore: opts.DueBefore, Now: opts.Now, SlackSeconds: slackSeconds(opts.Slack),
		})
	})
}

// ChannelOptions say which grant has push channel work.
type ChannelOptions struct {
	// Provider is the provider whose grants are claimed.
	Provider string
	// Skip are grants this round has handled already.
	Skip []uuid.UUID
	// Now is the time a channel is due for renewal by.
	Now time.Time
}

// ClaimForChannels is Claim for the grants of one provider that have push channel work: a calendar
// without a channel, a channel to renew or a channel to stop. It takes the lock of the poller, so
// the keeper of the channels and the poller never hold one grant at once. fn decides what to do
// from the state it reads under the lock.
func (s *Store) ClaimForChannels(ctx context.Context, opts ChannelOptions, fn func(ctx context.Context, w *Work) error) (uuid.UUID, bool, error) {
	return s.claim(ctx, opts.Skip, fn, func(ctx context.Context, q *sqlcgen.Queries, skip []uuid.UUID) (sqlcgen.CalendarGrant, error) {
		return q.ClaimChannelGrant(ctx, sqlcgen.ClaimChannelGrantParams{Skip: skip, Now: opts.Now, Provider: opts.Provider})
	}, nil)
}

// claim locks the grant that next returns and calls fn with it in one transaction. stillDue, when
// set, is asked once the organization is set: a grant that is not due any more is skipped.
func (s *Store) claim(ctx context.Context, skipped []uuid.UUID, fn func(ctx context.Context, w *Work) error,
	next func(ctx context.Context, q *sqlcgen.Queries, skip []uuid.UUID) (sqlcgen.CalendarGrant, error),
	stillDue func(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.CalendarGrant) (bool, error),
) (uuid.UUID, bool, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, false, fmt.Errorf("begin transaction: %w", err)
	}
	rollback := func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }
	q := sqlcgen.New(tx)
	skip := append([]uuid.UUID{}, skipped...)
	for {
		row, err := next(ctx, q, skip)
		if errors.Is(err, pgx.ErrNoRows) {
			rollback()
			return uuid.Nil, false, nil
		}
		if err != nil {
			rollback()
			return uuid.Nil, false, fmt.Errorf("claim a grant: %w", err)
		}
		// From here on the policies bind every statement to the organization of the grant.
		if err := db.SetOrganization(ctx, tx, row.OrganizationID); err != nil {
			rollback()
			return row.ID, false, err
		}
		if stillDue != nil {
			due, err := stillDue(ctx, q, row)
			if err != nil {
				rollback()
				return row.ID, false, fmt.Errorf("check the grant: %w", err)
			}
			if !due {
				skip = append(skip, row.ID)
				continue
			}
		}
		if err := fn(ctx, &Work{store: s, q: q, row: row}); err != nil {
			rollback()
			return row.ID, true, err
		}
		if err := tx.Commit(ctx); err != nil {
			return row.ID, true, fmt.Errorf("commit transaction: %w", err)
		}
		return row.ID, true, nil
	}
}

// Work is one claimed grant inside its transaction. It is the only way to read a credential.
type Work struct {
	store *Store
	q     *sqlcgen.Queries
	row   sqlcgen.CalendarGrant
}

// Grant returns the grant without its secrets.
func (w *Work) Grant() Grant { return grantOf(w.row) }

// Credential opens the credential. It returns ErrCredentialUnreadable when it does not open.
func (w *Work) Credential() (connector.Credential, error) { return w.store.openCredential(w.row) }

// KeyIsCurrent reports whether the credential is sealed with the current key.
func (w *Work) KeyIsCurrent() bool { return w.row.CredentialKeyID == w.store.Keys.Current() }

// SaveCredential seals the credential with the current key and stores it.
func (w *Work) SaveCredential(ctx context.Context, cred connector.Credential) error {
	updated, err := w.store.saveCredential(ctx, w.q, w.row, cred)
	if err != nil {
		return err
	}
	w.row = updated
	return nil
}

// saveCredential seals the credential for the grant of row and stores it. A credential without
// scopes keeps the scopes of the grant. It returns the row as stored.
func (s *Store) saveCredential(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.CalendarGrant, cred connector.Credential) (sqlcgen.CalendarGrant, error) {
	ciphertext, nonce, keyID, err := s.sealCredential(row.OrganizationID, row.ID, cred)
	if err != nil {
		return row, err
	}
	if cred.Scopes == nil {
		cred.Scopes = row.Scopes
	}
	if err := q.UpdateGrantCredential(ctx, sqlcgen.UpdateGrantCredentialParams{
		ID: row.ID, OrganizationID: row.OrganizationID, CredentialCiphertext: ciphertext,
		CredentialNonce: nonce, CredentialKeyID: keyID, Scopes: scopesOrEmpty(cred.Scopes), Now: s.now(),
	}); err != nil {
		return row, fmt.Errorf("store the credential: %w", err)
	}
	row.CredentialCiphertext, row.CredentialNonce, row.CredentialKeyID = ciphertext, nonce, keyID
	return row, nil
}

// NeedsAttention sets the grant to needs_attention with a reason code. The poller skips it
// until the person connects again.
func (w *Work) NeedsAttention(ctx context.Context, reason string) error {
	if err := w.q.SetGrantStatus(ctx, sqlcgen.SetGrantStatusParams{
		ID: w.row.ID, OrganizationID: w.row.OrganizationID, Status: StatusNeedsAttention,
		StatusReason: &reason, Now: w.store.now(),
	}); err != nil {
		return fmt.Errorf("set the status of the grant: %w", err)
	}
	w.row.Status, w.row.StatusReason = StatusNeedsAttention, &reason
	return nil
}

// SyncCalendars records a complete poll. Only polls can confirm a missing calendar.
func (w *Work) SyncCalendars(ctx context.Context, calendars []connector.Calendar, missedBefore time.Time) error {
	now := w.store.now()
	if err := syncCalendars(ctx, w.q, w.row.OrganizationID, w.row.ID, calendars, now); err != nil {
		return err
	}
	listed := make([]string, len(calendars))
	for i, c := range calendars {
		listed[i] = c.ID
	}
	return w.q.MarkMissingCalendars(ctx, sqlcgen.MarkMissingCalendarsParams{OrganizationID: w.row.OrganizationID, GrantID: w.row.ID, Now: now, MissedBefore: missedBefore, Listed: listed})
}

// CalendarsPolled records the attempt even when the provider could not list calendars.
func (w *Work) CalendarsPolled(ctx context.Context) error {
	return w.q.SetGrantCalendarsPolled(ctx, sqlcgen.SetGrantCalendarsPolledParams{OrganizationID: w.row.OrganizationID, ID: w.row.ID, Now: w.store.now()})
}

// RemoveGoneCalendars locks the organization after the poller releases the grant.
func (s *Store) RemoveGoneCalendars(ctx context.Context, org, grant uuid.UUID) (int, error) {
	var n int64
	err := db.InOrgTx(ctx, s.Pool, org, func(q *sqlcgen.Queries) error {
		if _, err := q.LockOrganization(ctx, org); err != nil {
			return err
		}
		if err := q.ReleaseExpiredSources(ctx, sqlcgen.ReleaseExpiredSourcesParams{OrganizationID: org, Now: s.now()}); err != nil {
			return err
		}
		var err error
		n, err = q.DeleteGoneCalendars(ctx, sqlcgen.DeleteGoneCalendarsParams{OrganizationID: org, GrantID: grant})
		return err
	})
	return int(n), err
}

func syncCalendars(ctx context.Context, q *sqlcgen.Queries, org, grant uuid.UUID, calendars []connector.Calendar, now time.Time) error {
	rows, err := q.ListCalendarsOfGrant(ctx, sqlcgen.ListCalendarsOfGrantParams{OrganizationID: org, GrantID: grant})
	if err != nil {
		return fmt.Errorf("list known calendars: %w", err)
	}
	known := make(map[string]bool, len(rows))
	for _, row := range rows {
		known[row.ProviderCalendarID] = true
	}
	track := len(rows) == 0
	for _, c := range calendars {
		if c.Hidden && !known[c.ID] {
			continue
		}
		id, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("make a calendar ID: %w", err)
		}
		if err := q.UpsertCalendar(ctx, sqlcgen.UpsertCalendarParams{
			ID: id, OrganizationID: org, GrantID: grant, ProviderCalendarID: c.ID,
			DisplayName: c.Name, Color: c.Color, AccessRole: string(c.Role), Tracked: track, Now: now,
		}); err != nil {
			return fmt.Errorf("store a calendar: %w", err)
		}
		track = false
	}
	return nil
}

// SyncCalendars stores the calendar list of a grant, outside a pass, with the rules of
// Work.SyncCalendars. The connect flow calls it with the calendars its check found. ErrNotFound
// when the organization has no such grant.
func (s *Store) SyncCalendars(ctx context.Context, org, grant uuid.UUID, calendars []connector.Calendar) error {
	err := db.InOrgTx(ctx, s.Pool, org, func(q *sqlcgen.Queries) error {
		if _, err := q.GetGrantForUpdate(ctx, sqlcgen.GetGrantForUpdateParams{ID: grant, OrganizationID: org}); err != nil {
			return err
		}
		return syncCalendars(ctx, q, org, grant, calendars, s.now())
	})
	if db.IsNoRows(err) {
		return ErrNotFound
	}
	return err
}

// Tracked is a calendar the poller reads.
type Tracked struct {
	ID                 uuid.UUID
	ProviderCalendarID string
	// Cursor is nil for a first pass, and when the stored token does not open.
	Cursor *connector.Cursor
}

// TrackedCalendars returns the tracked calendars of the grant with their cursors.
func (w *Work) TrackedCalendars(ctx context.Context) ([]Tracked, error) {
	rows, err := w.q.ListTrackedCalendars(ctx, sqlcgen.ListTrackedCalendarsParams{
		GrantID: w.row.ID, OrganizationID: w.row.OrganizationID,
	})
	if err != nil {
		return nil, fmt.Errorf("list the tracked calendars: %w", err)
	}
	out := make([]Tracked, 0, len(rows))
	for _, r := range rows {
		out = append(out, Tracked{
			ID: r.ID, ProviderCalendarID: r.ProviderCalendarID,
			Cursor: w.store.openCursor(w.row.OrganizationID, r.ID, r.SyncTokenCiphertext, r.SyncTokenNonce, r.SyncTokenKeyID),
		})
	}
	return out, nil
}

// SaveSync records a pass that worked: the new cursor sealed with the current key, the time,
// no error. eventsInWindow is set after a full pass and nil after an incremental one.
func (w *Work) SaveSync(ctx context.Context, calendarID uuid.UUID, cursor connector.Cursor, eventsInWindow *int) error {
	ciphertext, nonce, keyID, err := w.store.sealCursor(w.row.OrganizationID, calendarID, cursor)
	if err != nil {
		return err
	}
	var count *int32
	if eventsInWindow != nil {
		n := int32(min(*eventsInWindow, 1<<31-1)) //nolint:gosec // Bounded on the line above.
		count = &n
	}
	if err := w.q.SaveSyncSuccess(ctx, sqlcgen.SaveSyncSuccessParams{
		CalendarID: calendarID, OrganizationID: w.row.OrganizationID, SyncTokenCiphertext: ciphertext,
		SyncTokenNonce: nonce, SyncTokenKeyID: &keyID, Now: w.store.now(), EventsInWindow: count,
	}); err != nil {
		return fmt.Errorf("store the sync state: %w", err)
	}
	return nil
}

// SaveSyncError records the code of a failed pass. The token and the last good time stay.
func (w *Work) SaveSyncError(ctx context.Context, calendarID uuid.UUID, code connector.Code) error {
	c := string(code)
	if err := w.q.SaveSyncError(ctx, sqlcgen.SaveSyncErrorParams{
		CalendarID: calendarID, OrganizationID: w.row.OrganizationID, LastErrorCode: &c,
	}); err != nil {
		return fmt.Errorf("store the sync error: %w", err)
	}
	return nil
}

// ReplaceCredential gives a grant a new credential and sets it ok again. It is for a person who
// replaces a password the provider rejected. The account of the new credential has to be the
// account of the grant: ErrAccountMismatch otherwise, and ErrNotFound when the organization has
// no such grant. The poll interval stays.
func (s *Store) ReplaceCredential(ctx context.Context, org, account, grant uuid.UUID, acc connector.Account, cred connector.Credential) error {
	return db.InOrgTx(ctx, s.Pool, org, func(q *sqlcgen.Queries) error {
		row, err := q.GetGrant(ctx, sqlcgen.GetGrantParams{ID: grant, OrganizationID: org})
		if db.IsNoRows(err) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read the grant: %w", err)
		}
		if row.ProviderAccountID != acc.ID {
			return ErrAccountMismatch
		}
		ciphertext, nonce, keyID, err := s.sealCredential(org, grant, cred)
		if err != nil {
			return err
		}
		by := &account
		if err := q.ReconnectGrant(ctx, sqlcgen.ReconnectGrantParams{
			ID: grant, OrganizationID: org, ConnectedByAccountID: by, ProviderEmail: acc.Email,
			Scopes: scopesOrEmpty(cred.Scopes), CredentialCiphertext: ciphertext, CredentialNonce: nonce,
			CredentialKeyID: keyID, Now: s.now(),
		}); err != nil {
			return fmt.Errorf("update the grant: %w", err)
		}
		return nil
	})
}

// SetPollInterval sets the read interval of a grant. ErrInterval for a value out of range, and
// ErrNotFound when the organization has no such grant.
func (s *Store) SetPollInterval(ctx context.Context, org, grant uuid.UUID, d time.Duration) error {
	secs, err := pollSeconds(d)
	if err != nil {
		return err
	}
	if secs == nil {
		return ErrInterval
	}
	return s.writePollInterval(ctx, org, grant, secs)
}

// ResetPollInterval clears the override so the grant follows changes to the server interval.
func (s *Store) ResetPollInterval(ctx context.Context, org, grant uuid.UUID) error {
	return s.writePollInterval(ctx, org, grant, nil)
}

func (s *Store) writePollInterval(ctx context.Context, org, grant uuid.UUID, secs *int32) error {
	var n int64
	err := db.InOrgTx(ctx, s.Pool, org, func(q *sqlcgen.Queries) error {
		var err error
		n, err = q.SetGrantPollInterval(ctx, sqlcgen.SetGrantPollIntervalParams{
			ID: grant, OrganizationID: org, PollIntervalSeconds: secs, Now: s.now(),
		})
		return err
	})
	if err != nil {
		return fmt.Errorf("set the interval: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ListedCalendar is a calendar of a grant with the state of its last pass.
type ListedCalendar struct {
	Gone               bool
	ID                 uuid.UUID
	ProviderCalendarID string
	Name               string
	Color              string
	AccessRole         string
	Tracked            bool
	// LastErrorCode is the code of the last failed pass, empty when it worked.
	LastErrorCode string
	LastSyncedAt  *time.Time
}

// GrantView is a grant with its calendars, without any secret.
type GrantView struct {
	Grant     Grant
	CreatedAt time.Time
	Calendars []ListedCalendar
}

// ListGrants returns the grants of the organization with their calendars.
func (s *Store) ListGrants(ctx context.Context, org uuid.UUID) ([]GrantView, error) {
	return s.views(ctx, org, nil)
}

// GetGrantView returns one grant with its calendars, or ErrNotFound.
func (s *Store) GetGrantView(ctx context.Context, org, id uuid.UUID) (GrantView, error) {
	v, err := s.views(ctx, org, &id)
	if err != nil {
		return GrantView{}, err
	}
	if len(v) == 0 {
		return GrantView{}, ErrNotFound
	}
	return v[0], nil
}

func (s *Store) views(ctx context.Context, org uuid.UUID, only *uuid.UUID) ([]GrantView, error) {
	var out []GrantView
	err := db.InOrgTx(ctx, s.Pool, org, func(q *sqlcgen.Queries) error {
		var rows []sqlcgen.CalendarGrant
		if only != nil {
			row, err := q.GetGrant(ctx, sqlcgen.GetGrantParams{ID: *only, OrganizationID: org})
			if db.IsNoRows(err) {
				return nil
			}
			if err != nil {
				return err
			}
			rows = []sqlcgen.CalendarGrant{row}
		} else {
			var err error
			if rows, err = q.ListGrants(ctx, org); err != nil {
				return err
			}
		}
		cals, err := q.ListCalendarViews(ctx, sqlcgen.ListCalendarViewsParams{OrganizationID: org, GrantID: only})
		if err != nil {
			return err
		}
		byGrant := map[uuid.UUID][]ListedCalendar{}
		for _, c := range cals {
			v := ListedCalendar{
				ID: c.ID, ProviderCalendarID: c.ProviderCalendarID, Name: c.DisplayName, Color: c.Color,
				AccessRole: c.AccessRole, Gone: c.GoneAt != nil, Tracked: c.Tracked, LastSyncedAt: c.LastSyncedAt,
			}
			if c.LastErrorCode != nil {
				v.LastErrorCode = *c.LastErrorCode
			}
			byGrant[c.GrantID] = append(byGrant[c.GrantID], v)
		}
		for _, r := range rows {
			out = append(out, GrantView{Grant: grantOf(r), CreatedAt: r.CreatedAt, Calendars: byGrant[r.ID]})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the grants: %w", err)
	}
	return out, nil
}

// SetTracked sets whether the poller reads a calendar of a grant. ErrNotFound when the
// organization has no such calendar in the grant, and ErrInUse when a connection uses the
// calendar and it would no longer be read.
func (s *Store) SetTracked(ctx context.Context, org, grant, calendar uuid.UUID, tracked bool) error {
	var n int64
	err := db.InOrgTx(ctx, s.Pool, org, func(q *sqlcgen.Queries) error {
		// The lock of the organization comes first: a create of a connection holds it, so a
		// calendar is not switched off while a new connection starts to use it.
		if _, err := q.LockOrganization(ctx, org); err != nil {
			if db.IsNoRows(err) {
				return ErrNotFound
			}
			return err
		}
		if tracked {
			row, err := q.GetCalendarForConnection(ctx, sqlcgen.GetCalendarForConnectionParams{ID: calendar, OrganizationID: org})
			if db.IsNoRows(err) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			if row.GrantID != grant {
				return ErrNotFound
			}
			if row.GoneAt != nil {
				return ErrGone
			}
		} else {
			if err := q.ReleaseExpiredSources(ctx, sqlcgen.ReleaseExpiredSourcesParams{OrganizationID: org, Now: s.now()}); err != nil {
				return err
			}
			inUse, err := q.CalendarInUse(ctx, sqlcgen.CalendarInUseParams{OrganizationID: org, GrantID: grant, CalendarID: calendar})
			if err != nil {
				return err
			}
			if inUse {
				return ErrInUse
			}
		}
		var err error
		n, err = q.SetCalendarTracked(ctx, sqlcgen.SetCalendarTrackedParams{
			ID: calendar, GrantID: grant, OrganizationID: org, Tracked: tracked,
		})
		return err
	})
	if errors.Is(err, ErrInUse) {
		return ErrInUse
	}
	if errors.Is(err, ErrNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("set tracked: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteGrant removes a grant with its calendars and sync state. ErrNotFound when the
// organization has no such grant, and ErrInUse when a connection uses one of its calendars. The
// token is not revoked at the provider.
func (s *Store) DeleteGrant(ctx context.Context, org, grant uuid.UUID) error {
	var n int64
	err := db.InOrgTx(ctx, s.Pool, org, func(q *sqlcgen.Queries) error {
		if _, err := q.LockOrganization(ctx, org); err != nil {
			if db.IsNoRows(err) {
				return ErrNotFound
			}
			return err
		}
		if err := q.ReleaseExpiredSources(ctx, sqlcgen.ReleaseExpiredSourcesParams{OrganizationID: org, Now: s.now()}); err != nil {
			return err
		}
		inUse, err := q.CalendarsOfGrantInUse(ctx, sqlcgen.CalendarsOfGrantInUseParams{OrganizationID: org, GrantID: grant})
		if err != nil {
			return err
		}
		if inUse {
			return ErrInUse
		}
		n, err = q.DeleteGrant(ctx, sqlcgen.DeleteGrantParams{ID: grant, OrganizationID: org})
		return err
	})
	if errors.Is(err, ErrInUse) {
		return ErrInUse
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == foreignKeyViolation {
		// A connection was made between the check and the delete.
		return ErrInUse
	}
	if err != nil {
		return fmt.Errorf("delete grant: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

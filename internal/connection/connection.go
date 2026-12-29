// SPDX-License-Identifier: Elastic-2.0

// Package connection is the model of the connections a person creates between two of their own
// calendars (decisions 0014 and 0015). The sync worker does the copying: this package only
// stores what the person wants and reads what the worker found.
//
// Every method takes the acting account and the organization it acts for. It first checks that
// the account is an active member of that organization. A connection of another organization is
// ErrNotFound, never anything else, so an ID tells a stranger nothing.
package connection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/calendar"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/calbridge/internal/projection"
	"github.com/ostendorf-cloud/calbridge/internal/share"
)

// The errors of connections.
var (
	ErrNotFound          = errors.New("connection: not found")
	ErrUnavailable       = errors.New("connection: share is unavailable")
	ErrExists            = errors.New("connection: the direction is taken")
	ErrLimit             = errors.New("connection: limit reached")
	ErrTargetNotWritable = errors.New("connection: the target cannot be written")
	// ErrEnding is the answer when an ending connection is changed, paused or resumed.
	ErrEnding = errors.New("connection: the connection is ending")
)

// The fields an InvalidError names, as the contract names them.
const (
	FieldSource   = "source_calendar_id"
	FieldTarget   = "target_calendar_id"
	FieldLevel    = "level"
	FieldMaxLevel = "max_level"
	FieldRules    = "rules"
)

// The reasons of an InvalidError.
const (
	ReasonInvalid   = "invalid"
	ReasonNotUnique = "not_unique"
)

// InvalidError is the error of an input that cannot be used.
type InvalidError struct {
	Field  string
	Reason string
}

func (e *InvalidError) Error() string { return "connection: invalid " + e.Field + ": " + e.Reason }

// The states of a connection (decision 0001).
const (
	StateActive = "active"
	StatePaused = "paused"
	StateEnding = "ending"
)

const (
	// DefaultPage is the size of a page when the caller names none.
	DefaultPage = 50
	// MaxPage is the largest page.
	MaxPage = 200
	// maxRules is more than the contract lets a connection have.
	maxRules = 1000

	providerGoogle = "google"
	directionKey   = "connections_direction_key"
)

// Rule is one per-event rule of a connection, in the order it is kept.
type Rule struct {
	ID     uuid.UUID
	Match  projection.Match
	Action projection.Action
}

// RuleInput is a rule a person sets. A nil ID is a new rule.
type RuleInput struct {
	ID     *uuid.UUID
	Match  projection.Match
	Action projection.Action
}

// Connection is a connection with the state of its copies.
type Connection struct {
	ShareLabel       string
	Trouble          bool
	ID               uuid.UUID
	ShareID          *uuid.UUID
	SourceCalendarID uuid.UUID
	TargetCalendarID uuid.UUID
	Level            projection.Level
	// MaxLevel is the level itself when none is set.
	MaxLevel             projection.Level
	State                string
	KeepCopies           bool
	CopiesSynced         int
	CopiesNeedsAttention int
	LastRunAt            *time.Time
	LastSyncedAt         *time.Time
	// NextRunAt is an estimate, and nil while the connection is paused.
	NextRunAt *time.Time
	// ErrorCode is empty when the last run worked or none has run. ErrorSide is source,
	// target or empty.
	ErrorCode string
	ErrorSide string
	CreatedAt time.Time
	UpdatedAt time.Time
	// Rules is set by every method but List.
	Rules []Rule
}

// Cursor is the place after the last entry of a page.
type Cursor struct {
	At time.Time
	ID uuid.UUID
}

// Page is a page of connections, the oldest first. Next is nil on the last page.
type Page struct {
	Connections []Connection
	Next        *Cursor
}

// Create is what a person sets for a new connection.
type Create struct {
	ShareID          *uuid.UUID
	SourceCalendarID uuid.UUID
	TargetCalendarID uuid.UUID
	Level            projection.Level
	// MaxLevel is empty when the person sets none.
	MaxLevel projection.Level
	Rules    []RuleInput
}

// Update is a change of a connection. A nil field stays.
type Update struct {
	Level    *projection.Level
	MaxLevel *projection.Level
	Rules    *[]RuleInput
}

// Service creates, changes and ends connections.
type Service struct {
	Pool *pgxpool.Pool
	// Now is the clock. The default is the wall clock.
	Now func() time.Time
	// MaxPerOrganization is how many connections an organization has at once.
	MaxPerOrganization int
	// Connectors decide which calendar can be a target.
	Connectors Connectors
	// Interval is the sync interval, for the estimate of the next run.
	Interval time.Duration
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// inOrg runs fn in a transaction of the organization, after it checked that the account is an
// active member of it.
func (s *Service) inOrg(ctx context.Context, actor, orgID uuid.UUID, fn func(q *sqlcgen.Queries) error) error {
	return db.InOrgTx(ctx, s.Pool, orgID, func(q *sqlcgen.Queries) error {
		ok, err := q.IsActiveMember(ctx, sqlcgen.IsActiveMemberParams{OrganizationID: orgID, AccountID: actor})
		if err != nil {
			return fmt.Errorf("check membership: %w", err)
		}
		if !ok {
			return ErrNotFound
		}
		return fn(q)
	})
}

// Create makes an active connection with its rules and switches on reading for the source.
func (s *Service) Create(ctx context.Context, actor, orgID uuid.UUID, in Create) (Connection, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return Connection{}, fmt.Errorf("make id: %w", err)
	}
	now := s.now()
	var out Connection
	err = db.InOrgTx(ctx, s.Pool, orgID, func(q *sqlcgen.Queries) error {
		// The lock comes first, so two creates of one organization count one after the other.
		if _, err := q.LockOrganization(ctx, orgID); err != nil {
			if db.IsNoRows(err) {
				return ErrNotFound
			}
			return fmt.Errorf("lock organization: %w", err)
		}
		ok, err := q.IsActiveMember(ctx, sqlcgen.IsActiveMemberParams{OrganizationID: orgID, AccountID: actor})
		if err != nil {
			return fmt.Errorf("check membership: %w", err)
		}
		if !ok {
			return ErrNotFound
		}
		var source sqlcgen.GetCalendarForConnectionRow
		var owner uuid.UUID
		if in.ShareID == nil {
			source, err = calendarOf(ctx, q, orgID, in.SourceCalendarID, FieldSource)
			if err != nil {
				return err
			}
		} else {
			if in.SourceCalendarID != uuid.Nil || in.Level != "" || in.MaxLevel != "" || in.Rules != nil {
				return &InvalidError{Field: "share_id", Reason: ReasonInvalid}
			}
			h, err := q.LockShareForOrganization(ctx, sqlcgen.LockShareForOrganizationParams{ID: *in.ShareID, OrganizationID: orgID})
			if db.IsNoRows(err) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			if h.ToOrganizationID == nil || *h.ToOrganizationID != orgID {
				return ErrNotFound
			}
			if h.State != "accepted" || h.SourceCalendarID == nil {
				return ErrUnavailable
			}
			gone, err := q.ShareSourceGone(ctx, h.ID)
			if err != nil {
				return err
			}
			if gone {
				return calendar.ErrGone
			}
			owner = h.FromOrganizationID
			source.ID = *h.SourceCalendarID
			in.Level = projection.Level(h.Level)
		}
		target, err := calendarOf(ctx, q, orgID, in.TargetCalendarID, FieldTarget)
		if err != nil {
			return err
		}
		if in.ShareID != nil {
			same, err := q.SharedCalendarMatches(ctx, sqlcgen.SharedCalendarMatchesParams{ShareID: *in.ShareID, TargetID: target.ID, OrganizationID: &orgID})
			if err != nil {
				return err
			}
			if same {
				return &InvalidError{Field: FieldTarget, Reason: ReasonNotUnique}
			}
		} else if sameCalendar(source, target) {
			return &InvalidError{Field: FieldTarget, Reason: ReasonNotUnique}
		}
		rules, err := newRules(in.Rules, nil)
		if err != nil {
			return err
		}
		if err := validate(in.Level, in.MaxLevel, rules); err != nil {
			return err
		}
		if !s.Connectors.Writable(target.Provider, target.Scopes, target.AccessRole) {
			return ErrTargetNotWritable
		}
		count, err := q.CountConnectionsOfOrganization(ctx, orgID)
		if err != nil {
			return fmt.Errorf("count connections: %w", err)
		}
		if count >= int64(s.MaxPerOrganization) {
			return ErrLimit
		}
		if err := q.InsertConnection(ctx, sqlcgen.InsertConnectionParams{
			ID: id, OrganizationID: orgID, ShareID: in.ShareID, SourceCalendarID: source.ID, TargetCalendarID: target.ID,
			Level: string(in.Level), MaxLevel: optional(in.MaxLevel), State: StateActive,
			CreatedByAccountID: &actor, Now: now,
		}); err != nil {
			if db.IsUniqueViolation(err, directionKey) || db.IsUniqueViolation(err, "connections_share_id_key") {
				return ErrExists
			}
			return fmt.Errorf("insert connection: %w", err)
		}
		if err := insertRules(ctx, q, orgID, id, rules, nil, now); err != nil {
			return err
		}
		if in.ShareID != nil {
			if err := share.AuditConnection(ctx, q, now, actor, orgID, owner, *in.ShareID); err != nil {
				return err
			}
		} else if _, err := q.SetCalendarTracked(ctx, sqlcgen.SetCalendarTrackedParams{
			ID: source.ID, GrantID: source.GrantID, OrganizationID: orgID, Tracked: true,
		}); err != nil {
			return fmt.Errorf("switch reading on: %w", err)
		}
		out, err = s.view(ctx, q, orgID, id)
		return err
	})
	if err != nil {
		return Connection{}, err
	}
	return out, nil
}

// Get returns one connection with its rules.
func (s *Service) Get(ctx context.Context, actor, orgID, id uuid.UUID) (Connection, error) {
	var out Connection
	err := s.inOrg(ctx, actor, orgID, func(q *sqlcgen.Queries) error {
		var err error
		out, err = s.view(ctx, q, orgID, id)
		return err
	})
	if err != nil {
		return Connection{}, err
	}
	return out, nil
}

// List returns one page of the connections of the organization, without their rules. A nil
// cursor starts at the oldest one. A limit of zero means DefaultPage.
func (s *Service) List(ctx context.Context, actor, orgID uuid.UUID, cursor *Cursor, limit int) (Page, error) {
	if limit <= 0 {
		limit = DefaultPage
	}
	limit = min(limit, MaxPage)
	params := sqlcgen.ListConnectionViewsParams{OrganizationID: orgID, RowLimit: int32(limit + 1)} //nolint:gosec // The limit is at most MaxPage + 1.
	if cursor != nil {
		params.CursorAt, params.CursorID = &cursor.At, &cursor.ID
	}
	var rows []sqlcgen.ListConnectionViewsRow
	err := s.inOrg(ctx, actor, orgID, func(q *sqlcgen.Queries) error {
		var err error
		rows, err = q.ListConnectionViews(ctx, params)
		if err != nil {
			return fmt.Errorf("list connections: %w", err)
		}
		return nil
	})
	if err != nil {
		return Page{}, err
	}
	now := s.now()
	page := Page{Connections: make([]Connection, 0, min(len(rows), limit))}
	for i, r := range rows {
		if i == limit {
			last := page.Connections[limit-1]
			page.Next = &Cursor{At: last.CreatedAt, ID: last.ID}
			break
		}
		page.Connections = append(page.Connections, s.project(r, now))
	}
	return page, nil
}

// Update changes the level, the highest level and the rules. The next run of the worker
// rewrites, adds or removes the copies.
func (s *Service) Update(ctx context.Context, actor, orgID, id uuid.UUID, in Update) (Connection, error) {
	return s.change(ctx, actor, orgID, id, func(q *sqlcgen.Queries, row *sqlcgen.LockConnectionRow, now time.Time) (bool, error) {
		if row.State == StateEnding {
			return false, ErrEnding
		}
		stored, err := q.ListConnectionRules(ctx, sqlcgen.ListConnectionRulesParams{
			OrganizationID: orgID, ConnectionID: id, RowLimit: maxRules,
		})
		if err != nil {
			return false, fmt.Errorf("list rules: %w", err)
		}
		if in.Level != nil {
			row.Level = string(*in.Level)
		}
		if in.MaxLevel != nil {
			row.MaxLevel = optional(*in.MaxLevel)
		}
		var rules []Rule
		created := map[uuid.UUID]time.Time{}
		for _, r := range stored {
			rule, err := ruleOf(r)
			if err != nil {
				return false, err
			}
			rules = append(rules, rule)
			created[r.ID] = r.CreatedAt
		}
		if in.Rules != nil {
			if rules, err = newRules(*in.Rules, created); err != nil {
				return false, err
			}
		}
		if err := validate(projection.Level(row.Level), levelOf(row.MaxLevel), rules); err != nil {
			return false, err
		}
		if in.Rules != nil {
			if err := q.DeleteConnectionRules(ctx, sqlcgen.DeleteConnectionRulesParams{OrganizationID: orgID, ConnectionID: id}); err != nil {
				return false, fmt.Errorf("delete rules: %w", err)
			}
			if err := insertRules(ctx, q, orgID, id, rules, created, now); err != nil {
				return false, err
			}
		}
		return true, nil
	})
}

// Pause stops the runs of a connection. Its copies stay. Pausing a paused one changes nothing.
func (s *Service) Pause(ctx context.Context, actor, orgID, id uuid.UUID) (Connection, error) {
	return s.change(ctx, actor, orgID, id, func(_ *sqlcgen.Queries, row *sqlcgen.LockConnectionRow, _ time.Time) (bool, error) {
		switch row.State {
		case StateEnding:
			return false, ErrEnding
		case StatePaused:
			return false, nil
		}
		row.State = StatePaused
		return true, nil
	})
}

// Resume lets the worker pass a paused connection again. The 14 days of the copies that need
// attention start again. Resuming an active one changes nothing.
func (s *Service) Resume(ctx context.Context, actor, orgID, id uuid.UUID) (Connection, error) {
	return s.change(ctx, actor, orgID, id, func(q *sqlcgen.Queries, row *sqlcgen.LockConnectionRow, now time.Time) (bool, error) {
		switch row.State {
		case StateEnding:
			return false, ErrEnding
		case StateActive:
			return false, nil
		}
		row.State = StateActive
		if _, err := q.RestartAttention(ctx, sqlcgen.RestartAttentionParams{OrganizationID: orgID, ConnectionID: id, Now: now}); err != nil {
			return false, fmt.Errorf("restart the grace period: %w", err)
		}
		return true, nil
	})
}

// Delete ends a connection. The worker does the rest and then removes it. With keep the copies
// stay in the target. While a connection ends and removes its copies, keep replaces that, and
// nothing turns keep back.
func (s *Service) Delete(ctx context.Context, actor, orgID, id uuid.UUID, keep bool) error {
	current, err := s.Get(ctx, actor, orgID, id)
	if err != nil {
		return err
	}
	if current.ShareID != nil {
		if keep {
			return &InvalidError{Field: "share_id", Reason: ReasonInvalid}
		}
		shares := share.Service{Pool: s.Pool, Now: s.Now}
		err := shares.End(ctx, actor, orgID, *current.ShareID)
		if errors.Is(err, share.ErrNotFound) {
			return ErrNotFound
		}
		return err
	}
	_, err = s.change(ctx, actor, orgID, id, func(_ *sqlcgen.Queries, row *sqlcgen.LockConnectionRow, _ time.Time) (bool, error) {
		if row.State == StateEnding && (row.KeepCopies || !keep) {
			return false, nil
		}
		row.State = StateEnding
		row.KeepCopies = keep
		return true, nil
	})
	return err
}

// change locks a connection, lets fn change the row and writes it when fn says so. A pass does
// not hold this lock, so a change does not wait for one.
func (s *Service) change(ctx context.Context, actor, orgID, id uuid.UUID,
	fn func(q *sqlcgen.Queries, row *sqlcgen.LockConnectionRow, now time.Time) (bool, error),
) (Connection, error) {
	now := s.now()
	var out Connection
	err := s.inOrg(ctx, actor, orgID, func(q *sqlcgen.Queries) error {
		row, err := q.LockConnection(ctx, sqlcgen.LockConnectionParams{ID: id, OrganizationID: orgID})
		if db.IsNoRows(err) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock connection: %w", err)
		}
		if row.ShareID != nil {
			return &InvalidError{Field: "share_id", Reason: ReasonInvalid}
		}
		write, err := fn(q, &row, now)
		if err != nil {
			return err
		}
		if write {
			if _, err := q.UpdateConnection(ctx, sqlcgen.UpdateConnectionParams{
				ID: id, OrganizationID: orgID, Level: row.Level, MaxLevel: row.MaxLevel, State: row.State,
				KeepCopies: row.KeepCopies, Now: now,
			}); err != nil {
				return fmt.Errorf("update connection: %w", err)
			}
		}
		out, err = s.view(ctx, q, orgID, id)
		return err
	})
	if err != nil {
		return Connection{}, err
	}
	return out, nil
}

// view reads one connection with its rules.
func (s *Service) view(ctx context.Context, q *sqlcgen.Queries, orgID, id uuid.UUID) (Connection, error) {
	rows, err := q.ListConnectionViews(ctx, sqlcgen.ListConnectionViewsParams{OrganizationID: orgID, ID: &id, RowLimit: 1})
	if err != nil {
		return Connection{}, fmt.Errorf("read connection: %w", err)
	}
	if len(rows) == 0 {
		return Connection{}, ErrNotFound
	}
	out := s.project(rows[0], s.now())
	stored, err := q.ListConnectionRules(ctx, sqlcgen.ListConnectionRulesParams{OrganizationID: orgID, ConnectionID: id, RowLimit: maxRules})
	if err != nil {
		return Connection{}, fmt.Errorf("list rules: %w", err)
	}
	out.Rules = make([]Rule, 0, len(stored))
	for _, r := range stored {
		rule, err := ruleOf(r)
		if err != nil {
			return Connection{}, err
		}
		out.Rules = append(out.Rules, rule)
	}
	return out, nil
}

func (s *Service) project(r sqlcgen.ListConnectionViewsRow, now time.Time) Connection {
	c := Connection{
		ID: r.ID, ShareID: r.ShareID, SourceCalendarID: r.SourceCalendarID, TargetCalendarID: r.TargetCalendarID,
		Level: projection.Level(r.Level), MaxLevel: levelOf(r.MaxLevel), State: r.State, KeepCopies: r.KeepCopies,
		CopiesSynced: int(r.CopiesSynced), CopiesNeedsAttention: int(r.CopiesNeedsAttention),
		LastRunAt: r.LastRunAt, LastSyncedAt: r.LastSyncedAt, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
	if c.MaxLevel == "" {
		c.MaxLevel = c.Level
	}
	if r.LastErrorCode != nil {
		c.ErrorCode = *r.LastErrorCode
	}
	if r.LastErrorSide != nil {
		c.ErrorSide = *r.LastErrorSide
	}
	if c.ShareID != nil {
		c.SourceCalendarID = uuid.Nil
		c.ShareLabel = r.ShareLabel
		c.Trouble = r.LastErrorCode != nil
		if c.ErrorSide != "target" {
			c.ErrorCode = ""
			c.ErrorSide = ""
		}
	}
	if c.State != StateEnding && (r.SourceGone || r.TargetGone) {
		c.ErrorCode = "calendar_gone"
		c.ErrorSide = "target"
		if r.SourceGone {
			c.ErrorSide = "source"
		}
		c.Trouble = c.ShareID != nil
		return c
	}
	if c.State != StatePaused {
		last := r.CreatedAt
		if r.LastRunAt != nil {
			last = *r.LastRunAt
		}
		next := last.Add(s.Interval)
		if next.Before(now) {
			next = now
		}
		c.NextRunAt = &next
	}
	return c
}

func calendarOf(ctx context.Context, q *sqlcgen.Queries, orgID, id uuid.UUID, field string) (sqlcgen.GetCalendarForConnectionRow, error) {
	row, err := q.GetCalendarForConnection(ctx, sqlcgen.GetCalendarForConnectionParams{ID: id, OrganizationID: orgID})
	if db.IsNoRows(err) {
		return row, &InvalidError{Field: field, Reason: ReasonInvalid}
	}
	if err != nil {
		return row, fmt.Errorf("read calendar: %w", err)
	}
	if row.GoneAt != nil {
		return row, calendar.ErrGone
	}
	return row, nil
}

// sameCalendar reports whether both are one calendar, so its events would be copied into
// itself. Two accounts can reach the same Google calendar. The ID of a calendar is unique
// across accounts at Google only.
func sameCalendar(source, target sqlcgen.GetCalendarForConnectionRow) bool {
	if source.ID == target.ID {
		return true
	}
	return source.Provider == providerGoogle && target.Provider == providerGoogle &&
		source.ProviderCalendarID == target.ProviderCalendarID
}

// newRules gives every rule its ID. A rule keeps an ID that the connection has, once.
func newRules(in []RuleInput, known map[uuid.UUID]time.Time) ([]Rule, error) {
	out := make([]Rule, 0, len(in))
	used := map[uuid.UUID]bool{}
	for _, r := range in {
		rule := Rule{Match: r.Match, Action: r.Action}
		if r.ID != nil {
			if _, ok := known[*r.ID]; !ok {
				return nil, &InvalidError{Field: FieldRules, Reason: ReasonInvalid}
			}
			if used[*r.ID] {
				return nil, &InvalidError{Field: FieldRules, Reason: ReasonNotUnique}
			}
			used[*r.ID] = true
			rule.ID = *r.ID
		} else {
			id, err := uuid.NewV7()
			if err != nil {
				return nil, fmt.Errorf("make id: %w", err)
			}
			rule.ID = id
		}
		out = append(out, rule)
	}
	return out, nil
}

// validate maps what the projection refuses to the field that holds it.
func validate(level, maxLevel projection.Level, rules []Rule) error {
	c := projection.Connection{Level: level, MaxLevel: maxLevel}
	for _, r := range rules {
		c.Rules = append(c.Rules, projection.Rule{Match: r.Match, Action: r.Action})
	}
	err := c.Validate()
	switch {
	case err == nil:
		return nil
	case !level.Valid():
		return &InvalidError{Field: FieldLevel, Reason: ReasonInvalid}
	case errors.Is(err, projection.ErrLevel):
		return &InvalidError{Field: FieldMaxLevel, Reason: ReasonInvalid}
	}
	return &InvalidError{Field: FieldRules, Reason: ReasonInvalid}
}

func insertRules(ctx context.Context, q *sqlcgen.Queries, orgID, connectionID uuid.UUID, rules []Rule,
	created map[uuid.UUID]time.Time, now time.Time,
) error {
	for i, r := range rules {
		match, err := json.Marshal(r.Match)
		if err != nil {
			return fmt.Errorf("encode the rule: %w", err)
		}
		at, ok := created[r.ID]
		if !ok {
			at = now
		}
		if err := q.InsertConnectionRule(ctx, sqlcgen.InsertConnectionRuleParams{
			ID: r.ID, OrganizationID: orgID, ConnectionID: connectionID,
			Position: int32(i), //nolint:gosec // A connection has few rules.
			Match:    match, Action: string(r.Action), CreatedAt: at, UpdatedAt: now,
		}); err != nil {
			return fmt.Errorf("insert rule: %w", err)
		}
	}
	return nil
}

func ruleOf(r sqlcgen.ListConnectionRulesRow) (Rule, error) {
	rule := Rule{ID: r.ID, Action: projection.Action(r.Action)}
	if err := json.Unmarshal(r.Match, &rule.Match); err != nil {
		return Rule{}, fmt.Errorf("decode the rule: %w", err)
	}
	return rule, nil
}

func optional(l projection.Level) *string {
	if l == "" {
		return nil
	}
	s := string(l)
	return &s
}

func levelOf(s *string) projection.Level {
	if s == nil {
		return ""
	}
	return projection.Level(*s)
}

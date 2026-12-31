// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/calendar"
	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/connector/icloud"
	"github.com/ostendorf-cloud/calbridge/internal/problem"
)

// DefaultICloudInterval is how often a new iCloud grant is read when the request names no interval.
const DefaultICloudInterval = 15 * time.Minute

// connectTimeout bounds the live check of a credential at iCloud, with its retries.
const connectTimeout = 45 * time.Second

// The errors of the grant routes. Their titles are fixed text and never hold what iCloud said.
var (
	ErrICloudCredentialRejected = &Error{Code: gen.ErrorCodeIcloudCredentialRejected, Title: "iCloud refused the Apple ID or the app-specific password"}
	ErrICloudAccountMismatch    = &Error{Code: gen.ErrorCodeIcloudAccountMismatch, Title: "The credential belongs to another iCloud account"}
	ErrGrantInUse               = &Error{Code: gen.ErrorCodeGrantInUse, Title: "A connection uses a calendar of this account"}
	ErrCalendarGone             = &Error{Code: gen.ErrorCodeCalendarGone, Title: "The calendar is no longer available"}
	ErrCalendarInUse            = &Error{Code: gen.ErrorCodeCalendarInUse, Title: "A connection uses this calendar"}
	ErrProviderUnavailable      = &Error{Code: gen.ErrorCodeProviderUnavailable, Title: "The provider did not answer"}
)

// GrantStore is the part of calendar.Store the routes use.
type GrantStore interface {
	CreateGrantWith(ctx context.Context, org, account uuid.UUID, provider string, acc connector.Account, cred connector.Credential, opts calendar.GrantOptions) (uuid.UUID, error)
	ReplaceCredential(ctx context.Context, org, account, grant uuid.UUID, acc connector.Account, cred connector.Credential) error
	SetPollInterval(ctx context.Context, org, grant uuid.UUID, d time.Duration) error
	ResetPollInterval(ctx context.Context, org, grant uuid.UUID) error
	ListGrants(ctx context.Context, org uuid.UUID) ([]calendar.GrantView, error)
	GetGrantView(ctx context.Context, org, id uuid.UUID) (calendar.GrantView, error)
	SyncCalendars(ctx context.Context, org, grant uuid.UUID, calendars []connector.Calendar) error
	SetTracked(ctx context.Context, org, grant, calendar uuid.UUID, tracked bool) error
	DeleteGrant(ctx context.Context, org, grant uuid.UUID) error
}

// ICloudConnector checks an Apple ID and an app-specific password with a live discovery.
type ICloudConnector interface {
	Connect(ctx context.Context, appleID string, password config.Secret) (connector.Account, connector.Credential, []connector.Calendar, error)
}

// Organizations finds the organization a session acts for. signin.Service is one.
type Organizations interface {
	PersonalOrganizationID(ctx context.Context, accountID uuid.UUID) (uuid.UUID, error)
}

// Grants implements the routes of the connected calendar accounts. They act for the personal
// organization of the session.
type Grants struct {
	Store         GrantStore
	ICloud        ICloudConnector
	Organizations Organizations
	// Writable says whether a calendar can be the target of a connection. Nil means none can.
	Writable func(provider string, scopes []string, role string) bool
}

func (g *Grants) org(ctx context.Context) (account, org uuid.UUID, err error) {
	a, ok := AccountFrom(ctx)
	if !ok {
		return uuid.Nil, uuid.Nil, ErrUnauthenticated
	}
	if g == nil || g.Store == nil || g.Organizations == nil {
		return uuid.Nil, uuid.Nil, ErrNotFound
	}
	org, err = g.Organizations.PersonalOrganizationID(ctx, a.ID)
	if err != nil {
		return uuid.Nil, uuid.Nil, ErrInternal.WithCause(err)
	}
	return a.ID, org, nil
}

// ListGrants returns the grants of the organization.
func (g *Grants) ListGrants(ctx context.Context, _ gen.ListGrantsRequestObject) (gen.ListGrantsResponseObject, error) {
	_, org, err := g.org(ctx)
	if err != nil {
		return nil, err
	}
	views, err := g.Store.ListGrants(ctx, org)
	if err != nil {
		return nil, ErrInternal.WithCause(err)
	}
	items := make([]gen.Grant, 0, len(views))
	for _, v := range views {
		items = append(items, g.grantOf(v))
	}
	return gen.ListGrants200JSONResponse{Items: items}, nil
}

// CreateICloudGrant connects an iCloud account.
func (g *Grants) CreateICloudGrant(ctx context.Context, req gen.CreateICloudGrantRequestObject) (gen.CreateICloudGrantResponseObject, error) {
	account, org, err := g.org(ctx)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, problem.Invalid(problem.Field("body", gen.Required))
	}
	appleID, password, interval, err := checkICloudBody(*req.Body)
	if err != nil {
		return nil, err
	}
	acc, cred, found, err := g.connect(ctx, appleID, password)
	if err != nil {
		return nil, err
	}
	id, err := g.Store.CreateGrantWith(ctx, org, account, "icloud", acc, cred, calendar.GrantOptions{
		PollInterval: interval, DefaultPollInterval: DefaultICloudInterval,
	})
	if err != nil {
		return nil, ErrInternal.WithCause(err)
	}
	// The check read the calendars: store them now, so the answer and the first list have them.
	if err := g.Store.SyncCalendars(ctx, org, id, found); err != nil {
		return nil, ErrInternal.WithCause(err)
	}
	view, err := g.Store.GetGrantView(ctx, org, id)
	if err != nil {
		return nil, ErrInternal.WithCause(err)
	}
	return gen.CreateICloudGrant201JSONResponse(g.grantOf(view)), nil
}

// ReplaceICloudCredential gives an iCloud grant a new password.
func (g *Grants) ReplaceICloudCredential(ctx context.Context, req gen.ReplaceICloudCredentialRequestObject) (gen.ReplaceICloudCredentialResponseObject, error) {
	account, org, err := g.org(ctx)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, problem.Invalid(problem.Field("body", gen.Required))
	}
	existing, err := g.Store.GetGrantView(ctx, org, req.GrantId)
	if errors.Is(err, calendar.ErrNotFound) || (err == nil && existing.Grant.Provider != "icloud") {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, ErrInternal.WithCause(err)
	}
	appleID, password, _, err := checkICloudBody(*req.Body)
	if err != nil {
		return nil, err
	}
	acc, cred, found, err := g.connect(ctx, appleID, password)
	if err != nil {
		return nil, err
	}
	switch err := g.Store.ReplaceCredential(ctx, org, account, req.GrantId, acc, cred); {
	case errors.Is(err, calendar.ErrAccountMismatch):
		return nil, ErrICloudAccountMismatch
	case errors.Is(err, calendar.ErrNotFound):
		return nil, ErrNotFound
	case err != nil:
		return nil, ErrInternal.WithCause(err)
	}
	if err := g.Store.SyncCalendars(ctx, org, req.GrantId, found); err != nil {
		return nil, ErrInternal.WithCause(err)
	}
	view, err := g.Store.GetGrantView(ctx, org, req.GrantId)
	if err != nil {
		return nil, ErrInternal.WithCause(err)
	}
	return gen.ReplaceICloudCredential200JSONResponse(g.grantOf(view)), nil
}

// UpdateGrant changes the read interval of a grant.
func (g *Grants) UpdateGrant(ctx context.Context, req gen.UpdateGrantRequestObject) (gen.UpdateGrantResponseObject, error) {
	_, org, err := g.org(ctx)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, problem.Invalid(problem.Field("body", gen.Required))
	}
	if seconds := req.Body.PollIntervalSeconds; seconds == nil {
		err = g.Store.ResetPollInterval(ctx, org, req.GrantId)
	} else {
		d := time.Duration(*seconds) * time.Second
		if d < calendar.MinPollInterval || d > calendar.MaxPollInterval {
			return nil, problem.Invalid(problem.Field("poll_interval_seconds", gen.OutOfRange))
		}
		err = g.Store.SetPollInterval(ctx, org, req.GrantId, d)
	}
	switch {
	case errors.Is(err, calendar.ErrNotFound):
		return nil, ErrNotFound
	case errors.Is(err, calendar.ErrInterval):
		return nil, problem.Invalid(problem.Field("poll_interval_seconds", gen.OutOfRange))
	case err != nil:
		return nil, ErrInternal.WithCause(err)
	}
	view, err := g.Store.GetGrantView(ctx, org, req.GrantId)
	if err != nil {
		return nil, ErrInternal.WithCause(err)
	}
	return gen.UpdateGrant200JSONResponse(g.grantOf(view)), nil
}

// UpdateGrantCalendar sets whether a calendar of a grant is read.
func (g *Grants) UpdateGrantCalendar(ctx context.Context, req gen.UpdateGrantCalendarRequestObject) (gen.UpdateGrantCalendarResponseObject, error) {
	_, org, err := g.org(ctx)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, problem.Invalid(problem.Field("body", gen.Required))
	}
	switch err := g.Store.SetTracked(ctx, org, req.GrantId, req.CalendarId, req.Body.Tracked); {
	case errors.Is(err, calendar.ErrNotFound):
		return nil, ErrNotFound
	case errors.Is(err, calendar.ErrInUse):
		return nil, ErrCalendarInUse
	case errors.Is(err, calendar.ErrGone):
		return nil, ErrCalendarGone
	case err != nil:
		return nil, ErrInternal.WithCause(err)
	}
	view, err := g.Store.GetGrantView(ctx, org, req.GrantId)
	if err != nil {
		return nil, ErrInternal.WithCause(err)
	}
	return gen.UpdateGrantCalendar200JSONResponse(g.grantOf(view)), nil
}

// DeleteGrant removes a connected account with its calendars.
func (g *Grants) DeleteGrant(ctx context.Context, req gen.DeleteGrantRequestObject) (gen.DeleteGrantResponseObject, error) {
	_, org, err := g.org(ctx)
	if err != nil {
		return nil, err
	}
	switch err := g.Store.DeleteGrant(ctx, org, req.GrantId); {
	case errors.Is(err, calendar.ErrNotFound):
		return nil, ErrNotFound
	case errors.Is(err, calendar.ErrInUse):
		return nil, ErrGrantInUse
	case err != nil:
		return nil, ErrInternal.WithCause(err)
	}
	loggerFrom(ctx).InfoContext(ctx, "grant removed", slog.String("result", "ok"), slog.String("grant_id", req.GrantId.String()))
	return gen.DeleteGrant204Response{}, nil
}

// checkICloudBody validates the fields of the credential and returns them in the form the
// connector takes.
func checkICloudBody(b gen.ICloudCredentials) (appleID string, password config.Secret, interval time.Duration, err error) {
	var fields []gen.FieldError
	id, ok := icloud.NormalizeAppleID(b.AppleId)
	switch {
	case b.AppleId == "":
		fields = append(fields, problem.Field("apple_id", gen.Required))
	case !ok:
		fields = append(fields, problem.Field("apple_id", gen.InvalidFormat))
	}
	pw := ""
	if b.AppPassword != nil {
		pw = *b.AppPassword
	}
	switch {
	case pw == "":
		fields = append(fields, problem.Field("app_password", gen.Required))
	case len(pw) > 128:
		fields = append(fields, problem.Field("app_password", gen.TooLong))
	}
	if b.PollIntervalSeconds != nil {
		interval = time.Duration(*b.PollIntervalSeconds) * time.Second
		if interval < calendar.MinPollInterval || interval > calendar.MaxPollInterval {
			fields = append(fields, problem.Field("poll_interval_seconds", gen.OutOfRange))
		}
	}
	if len(fields) > 0 {
		return "", "", 0, problem.Invalid(fields...)
	}
	return id, config.Secret(pw), interval, nil
}

// connect runs the live check at iCloud and maps its codes to the errors of the contract. Only
// 401 means the credential is wrong. Any other failure of iCloud is "not available": nothing
// is stored either way.
func (g *Grants) connect(ctx context.Context, appleID string, password config.Secret) (connector.Account, connector.Credential, []connector.Calendar, error) {
	if g.ICloud == nil {
		return connector.Account{}, connector.Credential{}, nil, ErrNotFound
	}
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	acc, cred, found, err := g.ICloud.Connect(ctx, appleID, password)
	switch code := connector.CodeOf(err); {
	case err == nil:
		return acc, cred, found, nil
	case code == connector.CodeReauthorize:
		return connector.Account{}, connector.Credential{}, nil, ErrICloudCredentialRejected
	case code != "":
		return connector.Account{}, connector.Credential{}, nil, ErrProviderUnavailable
	case errors.Is(err, context.DeadlineExceeded):
		return connector.Account{}, connector.Credential{}, nil, ErrProviderUnavailable
	default:
		return connector.Account{}, connector.Credential{}, nil, ErrInternal.WithCause(err)
	}
}

func (g *Grants) grantOf(v calendar.GrantView) gen.Grant {
	out := gen.Grant{
		Id: v.Grant.ID, Provider: gen.GrantProvider(v.Grant.Provider), Email: v.Grant.Email,
		Status: gen.GrantStatus(v.Grant.Status), CreatedAt: v.CreatedAt, Calendars: make([]gen.GrantCalendar, 0, len(v.Calendars)),
	}
	if v.Grant.StatusReason != "" {
		r := v.Grant.StatusReason
		out.StatusReason = &r
	}
	if v.Grant.PollInterval > 0 {
		n := int(v.Grant.PollInterval / time.Second)
		out.PollIntervalSeconds = &n
	}
	for _, c := range v.Calendars {
		gc := gen.GrantCalendar{
			Id: c.ID, Name: c.Name, Color: c.Color, AccessRole: gen.GrantCalendarAccessRole(c.AccessRole), Tracked: c.Tracked,
			Gone: c.Gone, Writable: !c.Gone && g.Writable != nil && g.Writable(v.Grant.Provider, v.Grant.Scopes, c.AccessRole),
		}
		if c.LastErrorCode != "" {
			code := c.LastErrorCode
			gc.LastErrorCode = &code
		}
		out.Calendars = append(out.Calendars, gc)
	}
	return out
}

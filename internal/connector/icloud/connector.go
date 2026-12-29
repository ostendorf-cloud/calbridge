// SPDX-License-Identifier: Elastic-2.0

// Package icloud is the iCloud provider of the connector interface. iCloud has no OAuth and no
// push for other apps. It speaks CalDAV on caldav.icloud.com, and a person signs in with the
// Apple ID and an app-specific password. The client is small on purpose: discovery, the
// calendar list, the change reports of RFC 6578 and the writes of a copy, on net/http and
// encoding/xml.
//
// A credential has the Apple ID in Username and the app-specific password in AccessToken. It
// does not expire. When iCloud answers 401 the Reader returns CodeReauthorize and Refresh
// returns it again, so the poller puts the grant into needs_attention: the person replaces the
// password.
//
// The ID of a calendar is its path on the CalDAV host. The home set can live on a partition
// host (pNN-caldav.icloud.com), so every call finds the home again and never keeps a host.
// The ID of an event is the path of its resource, and an occurrence of a series adds
// "#" and its start. SeriesID is the path of the resource. In an incremental pass, Removed lists
// the path of every resource that is gone and of every resource that changed: the caller drops
// what it knows of these paths first and then adds Events. A full pass has no Removed.
//
// The provider is a Reader and a Writer (decision 0006-copy-writer). Create writes a copy as
// <calendar>/<copyID>.ics and returns that path, which is the ID the Reader gives the event. Update
// sends If-Match: *, and a resource that is gone answers CodeNotFound. The object holds the fields of
// the Copy, the marker X-CALBRIDGE-COPY-ID and the UID of the copy, never the UID of the source,
// attendees or alarms.
package icloud

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

// DefaultBaseURL is where the CalDAV discovery of iCloud starts.
const DefaultBaseURL = "https://caldav.icloud.com"

var (
	_ connector.Reader = (*Provider)(nil)
	_ connector.Writer = (*Provider)(nil)
)

// NoExpiry is the expiry of a credential: an app-specific password lives until the person
// revokes it, so the poller never renews it.
var NoExpiry = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)

// windowStep is how far the window start may fall behind before a full pass starts with a
// fresh window.
const windowStep = 7 * 24 * time.Hour

// Provider implements connector.Authorizer and connector.Reader for iCloud.
type Provider struct {
	// BaseURL is the address discovery starts at. Only tests change it.
	BaseURL string
	// AllowHost says which hosts get the credential. The default is the host of BaseURL and its
	// partition hosts.
	AllowHost func(host string) bool
	// HTTP is the client for every call. It needs a timeout and must not follow redirects.
	HTTP *http.Client
	// Sleep waits for d or until ctx ends. It returns the error of ctx.
	Sleep func(ctx context.Context, d time.Duration) error
	// Jitter returns a number in [0, 1) for the backoff.
	Jitter func() float64
	// Now is the clock for Retry-After dates.
	Now func() time.Time
}

var (
	_ connector.Authorizer = (*Provider)(nil)
	_ connector.Reader     = (*Provider)(nil)
)

// New returns a Provider for iCloud.
func New() *Provider {
	return &Provider{
		BaseURL: DefaultBaseURL,
		HTTP: &http.Client{
			Timeout: 30 * time.Second,
			// The client follows a redirect itself, so the credential only goes to allowed hosts.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		Sleep:  sleep,
		Jitter: rand.Float64,
		Now:    time.Now,
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// ErrNotSupported is the answer of the OAuth methods: iCloud has no authorization code flow.
var ErrNotSupported = errors.New("icloud: the sign-in has no authorization code flow")

// AuthCodeURL returns an empty address: there is no authorization page.
func (p *Provider) AuthCodeURL(_, _ string) string { return "" }

// Exchange is not supported. Connect takes the Apple ID and the app-specific password.
func (p *Provider) Exchange(context.Context, string, string) (connector.Credential, connector.Account, error) {
	return connector.Credential{}, connector.Account{}, ErrNotSupported
}

// Refresh cannot renew an app-specific password. It says the person has to connect again, which
// is what the poller does with a credential that iCloud rejected.
func (p *Provider) Refresh(context.Context, connector.Credential) (connector.Credential, error) {
	return connector.Credential{}, &connector.Error{Code: connector.CodeReauthorize}
}

// NormalizeAppleID trims and lower-cases an Apple ID. It reports false for a value that is
// empty, too long or has no @.
func NormalizeAppleID(id string) (string, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" || len(id) > 254 || !strings.Contains(id, "@") || strings.ContainsAny(id, " \t\r\n:") {
		return "", false
	}
	return id, true
}

// Connect checks an Apple ID and an app-specific password with a live discovery and a list of
// the calendars. It returns the account (the principal path is its ID), the credential to store
// and the calendars. A password iCloud refuses is CodeReauthorize.
func (p *Provider) Connect(ctx context.Context, appleID string, password config.Secret) (connector.Account, connector.Credential, []connector.Calendar, error) {
	id, ok := NormalizeAppleID(appleID)
	if !ok || password.Reveal() == "" {
		return connector.Account{}, connector.Credential{}, nil, &connector.Error{Code: connector.CodeReauthorize}
	}
	cred := connector.Credential{Username: id, AccessToken: password, Expiry: NoExpiry, Scopes: []string{}}
	loc, err := p.discover(ctx, cred)
	if err != nil {
		return connector.Account{}, connector.Credential{}, nil, err
	}
	calendars, err := p.list(ctx, cred, loc)
	if err != nil {
		return connector.Account{}, connector.Credential{}, nil, err
	}
	return connector.Account{ID: loc.principal.Path, Email: id}, cred, calendars, nil
}

// Calendars lists the VEVENT calendars of the account, the default one first.
func (p *Provider) Calendars(ctx context.Context, cred connector.Credential) ([]connector.Calendar, error) {
	loc, err := p.discover(ctx, cred)
	if err != nil {
		return nil, err
	}
	return p.list(ctx, cred, loc)
}

func (p *Provider) list(ctx context.Context, cred connector.Credential, loc location) ([]connector.Calendar, error) {
	ms, at, err := p.propfind(ctx, cred, loc.home.String(), "1", propfindCalendars)
	if err != nil {
		return nil, err
	}
	if len(ms.Responses) == 0 {
		return nil, &connector.Error{Code: connector.CodeInvalidResponse}
	}
	var out []connector.Calendar
	for _, r := range ms.Responses {
		pr := r.okProp()
		if code := statusCode(r.Status); r.href() == "" || pr.ResourceType.XMLName.Local == "" || (r.Status != "" && (code < 200 || code >= 300)) {
			return nil, &connector.Error{Code: connector.CodeInvalidResponse}
		}
		if pr.ResourceType.Calendar == nil || !supportsEvents(pr) {
			continue
		}
		u, err := resolve(at, r.href())
		if err != nil {
			return nil, err
		}
		if !strings.HasSuffix(u.Path, "/") {
			u.Path += "/"
		}
		if u.Path == loc.home.Path {
			continue
		}
		out = append(out, connector.Calendar{
			ID: u.Path, Name: strings.TrimSpace(pr.DisplayName), Color: colorOf(pr.Color), Role: roleOf(pr),
		})
	}
	// The default calendar of iCloud is "home". Without one, the order of the server stays.
	slices.SortStableFunc(out, func(a, b connector.Calendar) int {
		return boolInt(isHome(b.ID)) - boolInt(isHome(a.ID))
	})
	return out, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func isHome(id string) bool { return strings.HasSuffix(id, "/home/") }

// supportsEvents reports whether a calendar holds VEVENT. Task lists hold VTODO only.
func supportsEvents(pr prop) bool {
	if len(pr.SupportedSet.Comps) == 0 {
		return true
	}
	for _, c := range pr.SupportedSet.Comps {
		if strings.EqualFold(c.Name, "VEVENT") {
			return true
		}
	}
	return false
}

// roleOf maps the privileges of the account on a calendar. Only the owner may change the
// properties of a calendar. A writer may change its events. Anything else reads.
func roleOf(pr prop) connector.Role {
	priv := pr.privileges()
	canWrite := priv["write"] || priv["write-content"] || priv["bind"] || priv["all"]
	switch {
	case priv["all"] || (priv["write-properties"] && canWrite):
		return connector.RoleOwner
	case canWrite:
		return connector.RoleWriter
	default:
		return connector.RoleReader
	}
}

// colorOf turns the Apple color #RRGGBBAA into #RRGGBB.
func colorOf(c string) string {
	c = strings.TrimSpace(c)
	if len(c) == 9 && c[0] == '#' {
		return strings.ToUpper(c[:7])
	}
	return strings.ToUpper(c)
}

// cursorToken is what the Token of a cursor holds: the change marker and the sync token.
type cursorToken struct {
	CTag      string `json:"ctag"`
	SyncToken string `json:"sync_token"`
}

// Changes reads what changed in a calendar since the cursor. A calendar whose ctag did not move
// costs one request. Otherwise the pass asks for the changes since the sync token (RFC 6578).
// Without a cursor, with a window that fell a week behind, without a token, or with a token the
// server no longer knows, it reads the whole window and sets Full.
func (p *Provider) Changes(ctx context.Context, cred connector.Credential, calendarID string, cursor *connector.Cursor, now time.Time) (connector.Changes, error) {
	loc, err := p.discover(ctx, cred)
	if err != nil {
		return connector.Changes{}, err
	}
	cal, err := loc.calendarURL(calendarID)
	if err != nil {
		return connector.Changes{}, err
	}
	state, err := p.state(ctx, cred, cal)
	if err != nil {
		return connector.Changes{}, err
	}

	fresh := connector.WindowAt(now)
	window, full := fresh, true
	var known cursorToken
	if cursor != nil && cursor.Token != "" && fresh.Start.Sub(cursor.Window.Start) <= windowStep &&
		json.Unmarshal([]byte(cursor.Token), &known) == nil && known.SyncToken != "" {
		window, full = cursor.Window, false
	}
	if !full && state.ctag != "" && state.ctag == known.CTag {
		return connector.Changes{Next: *cursor}, nil
	}

	var (
		resources []resource
		removed   []string
		next      = cursorToken{CTag: state.ctag, SyncToken: state.syncToken}
	)
	if !full {
		res, err := p.syncCollection(ctx, cred, cal, known.SyncToken)
		switch {
		case errors.Is(err, errTokenExpired):
			full = true
		case err != nil:
			return connector.Changes{}, err
		default:
			// Every changed resource is dropped by the caller and then added again from Events: an
			// edit can remove occurrences, turn a series into one event, or leave an object that
			// no longer reads.
			removed = append(removed, res.deleted...)
			removed = append(removed, res.changed...)
			next.SyncToken = res.token
			if len(res.changed) > 0 {
				resources, err = p.multiget(ctx, cred, cal, res.changed)
				if err != nil {
					return connector.Changes{}, err
				}
			}
		}
	}
	if full {
		window = fresh
		removed = nil
		resources, err = p.calendarQuery(ctx, cred, cal, window)
		if err != nil {
			return connector.Changes{}, err
		}
	}

	var events []connector.Event
	for _, r := range resources {
		evs, err := parseCalendar(r.href, r.data, window)
		if err != nil {
			// One object that cannot be read does not stop the others.
			continue
		}
		events = append(events, evs...)
	}
	token, err := json.Marshal(next)
	if err != nil {
		return connector.Changes{}, &connector.Error{Code: connector.CodeInvalidResponse}
	}
	return connector.Changes{
		Events: events, Removed: removed, Full: full,
		Next: connector.Cursor{Window: window, Token: string(token)},
	}, nil
}

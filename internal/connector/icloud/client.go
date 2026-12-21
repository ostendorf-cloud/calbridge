// SPDX-License-Identifier: Elastic-2.0

package icloud

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

const (
	maxRetries    = 3
	maxRetryAfter = 60 * time.Second
	baseBackoff   = time.Second
	// maxBody bounds an answer. A calendar of a person is far below it.
	maxBody       = 32 << 20
	maxRedirects  = 5
	multigetBatch = 50
)

// response is one answer of the server. It lives in memory for the length of a call.
type response struct {
	status int
	header http.Header
	body   []byte
	// url is the address that answered, after the redirects.
	url *url.URL
}

type request struct {
	method string
	url    string
	header http.Header
	body   []byte
}

// do sends a request with Basic auth. It follows redirects by hand, so the credential only goes
// to an allowed host and the method and body stay the same. It retries 429, 503 and 504. It
// returns an error for a failure of the transport or a body over the limit. A status of the
// server, also an error status, is in the response: the caller decides. No error holds the
// address, a header or a body.
func (p *Provider) do(ctx context.Context, cred connector.Credential, r request) (response, error) {
	for attempt := 0; ; attempt++ {
		resp, err := p.send(ctx, cred, r)
		if err != nil {
			return response{}, err
		}
		if !retryable(resp.status) {
			return resp, nil
		}
		retryAfter, hasHeader := p.parseRetryAfter(resp.header.Get("Retry-After"))
		if attempt >= maxRetries {
			return resp, nil
		}
		if err := p.Sleep(ctx, p.wait(attempt, retryAfter, hasHeader)); err != nil {
			return response{}, fmt.Errorf("wait to retry: %w", err)
		}
	}
}

func retryable(status int) bool {
	return status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable ||
		status == http.StatusGatewayTimeout
}

func (p *Provider) send(ctx context.Context, cred connector.Credential, r request) (response, error) {
	target := r.url
	for range maxRedirects + 1 {
		u, err := p.checkURL(target)
		if err != nil {
			return response{}, err
		}
		req, err := http.NewRequestWithContext(ctx, r.method, u.String(), bytes.NewReader(r.body))
		if err != nil {
			return response{}, &connector.Error{Code: connector.CodeInvalidResponse}
		}
		for k, v := range r.header {
			req.Header[k] = v
		}
		req.SetBasicAuth(cred.Username, cred.AccessToken.Reveal())
		req.Header.Set("User-Agent", "calbridge")
		resp, err := p.HTTP.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return response{}, ctx.Err()
			}
			// The text of the error holds the address. Say the code only.
			return response{}, &connector.Error{Code: connector.CodeUnavailable}
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
		_ = resp.Body.Close()
		if err != nil {
			if ctx.Err() != nil {
				return response{}, ctx.Err()
			}
			return response{}, &connector.Error{Code: connector.CodeUnavailable}
		}
		if len(body) > maxBody {
			return response{}, &connector.Error{Code: connector.CodeInvalidResponse}
		}
		switch resp.StatusCode {
		case http.StatusMovedPermanently, http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
			loc := resp.Header.Get("Location")
			if loc == "" {
				return response{}, &connector.Error{Code: connector.CodeInvalidResponse}
			}
			next, err := u.Parse(loc)
			if err != nil {
				return response{}, &connector.Error{Code: connector.CodeInvalidResponse}
			}
			target = next.String()
			continue
		}
		return response{status: resp.StatusCode, header: resp.Header, body: body, url: u}, nil
	}
	return response{}, &connector.Error{Code: connector.CodeInvalidResponse}
}

// checkURL accepts an address the credential may be sent to: the scheme of the base address
// and the base host or one of its partition hosts (pNN-caldav.icloud.com).
func (p *Provider) checkURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	base, berr := url.Parse(p.BaseURL)
	if err != nil || berr != nil || u.User != nil || u.Scheme != base.Scheme || !p.hostAllowed(u.Hostname()) {
		return nil, &connector.Error{Code: connector.CodeInvalidResponse}
	}
	return u, nil
}

func (p *Provider) hostAllowed(host string) bool {
	if host == "" {
		return false
	}
	if p.AllowHost != nil {
		return p.AllowHost(host)
	}
	base, err := url.Parse(p.BaseURL)
	if err != nil {
		return false
	}
	b := base.Hostname()
	return host == b || strings.HasSuffix(host, "-"+b)
}

// wait is how long to wait before a retry. A Retry-After header wins, capped, and the backoff
// grows by a factor of two with some jitter otherwise.
func (p *Provider) wait(attempt int, retryAfter time.Duration, hasHeader bool) time.Duration {
	if hasHeader {
		return min(retryAfter, maxRetryAfter)
	}
	d := baseBackoff << attempt
	return d + time.Duration(p.Jitter()*float64(d)/2)
}

// parseRetryAfter reads seconds or an HTTP date.
func (p *Provider) parseRetryAfter(v string) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	if n, err := strconv.Atoi(v); err == nil && n >= 0 {
		return time.Duration(n) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(0, t.Sub(p.Now())), true
	}
	return 0, false
}

// statusError turns an error status into a code. It returns nil for a status below 300.
func (p *Provider) statusError(r response) error {
	switch {
	case r.status < 300:
		return nil
	case r.status == http.StatusUnauthorized:
		return &connector.Error{Code: connector.CodeReauthorize}
	case r.status == http.StatusForbidden:
		return &connector.Error{Code: connector.CodeForbidden}
	case r.status == http.StatusNotFound:
		return &connector.Error{Code: connector.CodeNotFound}
	case r.status == http.StatusTooManyRequests:
		ra, _ := p.parseRetryAfter(r.header.Get("Retry-After"))
		return &connector.Error{Code: connector.CodeThrottled, RetryAfter: ra}
	case r.status >= 500:
		return &connector.Error{Code: connector.CodeUnavailable}
	default:
		return &connector.Error{Code: connector.CodeInvalidResponse}
	}
}

// resolve returns the address of an href of a response, in the host of that response.
func resolve(base *url.URL, href string) (*url.URL, error) {
	u, err := base.Parse(href)
	if err != nil {
		return nil, &connector.Error{Code: connector.CodeInvalidResponse}
	}
	u.Fragment, u.RawQuery = "", ""
	return u, nil
}

// propfind sends a PROPFIND and returns the multistatus.
func (p *Provider) propfind(ctx context.Context, cred connector.Credential, target string, depth string, body string) (multistatus, *url.URL, error) {
	resp, err := p.do(ctx, cred, request{
		method: "PROPFIND", url: target, body: []byte(body),
		header: http.Header{"Depth": {depth}, "Content-Type": {"application/xml; charset=utf-8"}},
	})
	if err != nil {
		return multistatus{}, nil, err
	}
	return p.multistatus(resp)
}

func (p *Provider) multistatus(resp response) (multistatus, *url.URL, error) {
	if err := p.statusError(resp); err != nil {
		return multistatus{}, nil, err
	}
	if resp.status != http.StatusMultiStatus {
		return multistatus{}, nil, &connector.Error{Code: connector.CodeInvalidResponse}
	}
	ms, err := parseMultistatus(resp.body)
	if err != nil {
		return multistatus{}, nil, &connector.Error{Code: connector.CodeInvalidResponse}
	}
	return ms, resp.url, nil
}

// location is where the calendars of the account are: the principal and the home set.
type location struct {
	principal *url.URL
	home      *url.URL
}

// discover finds the principal and the calendar home of the account. The home set can live on a
// partition host: the client follows what iCloud returns and never builds that host itself.
func (p *Provider) discover(ctx context.Context, cred connector.Credential) (location, error) {
	ms, at, err := p.propfind(ctx, cred, strings.TrimRight(p.BaseURL, "/")+"/", "0", propfindPrincipal)
	if err != nil {
		return location{}, err
	}
	var principalHref string
	for _, r := range ms.Responses {
		if h := r.okProp().Principal.Href; h != "" {
			principalHref = strings.TrimSpace(h)
			break
		}
	}
	if principalHref == "" {
		return location{}, &connector.Error{Code: connector.CodeInvalidResponse}
	}
	principal, err := resolve(at, principalHref)
	if err != nil {
		return location{}, err
	}
	if _, err := p.checkURL(principal.String()); err != nil {
		return location{}, err
	}

	ms, at, err = p.propfind(ctx, cred, principal.String(), "0", propfindHome)
	if err != nil {
		return location{}, err
	}
	var homeHref string
	for _, r := range ms.Responses {
		if h := r.okProp().Home.Href; h != "" {
			homeHref = strings.TrimSpace(h)
			break
		}
	}
	if homeHref == "" {
		return location{}, &connector.Error{Code: connector.CodeInvalidResponse}
	}
	home, err := resolve(at, homeHref)
	if err != nil {
		return location{}, err
	}
	if _, err := p.checkURL(home.String()); err != nil {
		return location{}, err
	}
	return location{principal: principal, home: home}, nil
}

// calendarURL returns the address of a calendar on the home host. id is the path of the
// calendar, the ID the connector gives it.
func (l location) calendarURL(id string) (*url.URL, error) {
	if !strings.HasPrefix(id, "/") || strings.HasPrefix(id, "//") || strings.ContainsAny(id, "?#") {
		return nil, &connector.Error{Code: connector.CodeNotFound}
	}
	u := *l.home
	u.Path, u.RawPath, u.RawQuery, u.Fragment = id, "", "", ""
	return &u, nil
}

// collectionState is the change marker of a calendar.
type collectionState struct {
	ctag      string
	syncToken string
}

func (p *Provider) state(ctx context.Context, cred connector.Credential, cal *url.URL) (collectionState, error) {
	ms, _, err := p.propfind(ctx, cred, cal.String(), "0", propfindState)
	if err != nil {
		return collectionState{}, err
	}
	var s collectionState
	for _, r := range ms.Responses {
		pr := r.okProp()
		if pr.CTag != "" {
			s.ctag = strings.TrimSpace(pr.CTag)
		}
		if pr.SyncToken != "" {
			s.syncToken = strings.TrimSpace(pr.SyncToken)
		}
	}
	return s, nil
}

// syncResult is the answer of a sync-collection report.
type syncResult struct {
	changed []string
	deleted []string
	token   string
}

// errTokenExpired means the server does not know the sync token any more.
var errTokenExpired = errors.New("icloud: the sync token expired")

// syncCollection asks for the changes since token. It returns errTokenExpired when the server
// no longer knows the token (RFC 6578: a valid-sync-token precondition, 403 or 409).
func (p *Provider) syncCollection(ctx context.Context, cred connector.Credential, cal *url.URL, token string) (syncResult, error) {
	resp, err := p.do(ctx, cred, request{
		method: "REPORT", url: cal.String(), body: syncCollectionBody(token),
		header: http.Header{"Depth": {"0"}, "Content-Type": {"application/xml; charset=utf-8"}},
	})
	if err != nil {
		return syncResult{}, err
	}
	if (resp.status == http.StatusForbidden || resp.status == http.StatusConflict || resp.status == http.StatusInsufficientStorage) &&
		bytes.Contains(resp.body, []byte("valid-sync-token")) {
		return syncResult{}, errTokenExpired
	}
	ms, at, err := p.multistatus(resp)
	if err != nil {
		return syncResult{}, err
	}
	res := syncResult{token: strings.TrimSpace(ms.SyncToken)}
	if res.token == "" {
		return syncResult{}, &connector.Error{Code: connector.CodeInvalidResponse}
	}
	for _, r := range ms.Responses {
		h := r.href()
		if h == "" {
			continue
		}
		u, err := resolve(at, h)
		if err != nil {
			return syncResult{}, err
		}
		if u.Path == cal.Path {
			continue
		}
		status := statusCode(r.Status)
		if status == 0 {
			for _, ps := range r.Propstats {
				if c := statusCode(ps.Status); c != 0 && c != http.StatusOK {
					status = c
				}
			}
		}
		if status == http.StatusNotFound {
			res.deleted = append(res.deleted, u.Path)
			continue
		}
		res.changed = append(res.changed, u.Path)
	}
	return res, nil
}

// resource is one calendar object with its data.
type resource struct {
	href string
	data string
}

// calendarQuery reads every event that overlaps the window.
func (p *Provider) calendarQuery(ctx context.Context, cred connector.Credential, cal *url.URL, w connector.Window) ([]resource, error) {
	const layout = "20060102T150405Z"
	resp, err := p.do(ctx, cred, request{
		method: "REPORT", url: cal.String(),
		body:   calendarQueryBody(w.Start.UTC().Format(layout), w.End.UTC().Format(layout)),
		header: http.Header{"Depth": {"1"}, "Content-Type": {"application/xml; charset=utf-8"}},
	})
	if err != nil {
		return nil, err
	}
	return p.resources(resp, cal)
}

// multiget reads the data of the given resources, in batches.
func (p *Provider) multiget(ctx context.Context, cred connector.Credential, cal *url.URL, hrefs []string) ([]resource, error) {
	var out []resource
	for start := 0; start < len(hrefs); start += multigetBatch {
		chunk := hrefs[start:min(start+multigetBatch, len(hrefs))]
		resp, err := p.do(ctx, cred, request{
			method: "REPORT", url: cal.String(), body: multigetBody(chunk),
			header: http.Header{"Depth": {"1"}, "Content-Type": {"application/xml; charset=utf-8"}},
		})
		if err != nil {
			return nil, err
		}
		got, err := p.resources(resp, cal)
		if err != nil {
			return nil, err
		}
		out = append(out, got...)
	}
	return out, nil
}

func (p *Provider) resources(resp response, cal *url.URL) ([]resource, error) {
	ms, at, err := p.multistatus(resp)
	if err != nil {
		return nil, err
	}
	var out []resource
	for _, r := range ms.Responses {
		pr := r.okProp()
		if pr.CalendarData == "" || r.href() == "" {
			continue
		}
		u, err := resolve(at, r.href())
		if err != nil {
			return nil, err
		}
		if !strings.HasPrefix(u.Path, cal.Path) {
			// A resource outside the calendar is not one we asked for.
			continue
		}
		out = append(out, resource{href: u.Path, data: pr.CalendarData})
	}
	return out, nil
}

// Create writes the copy as the resource <calendar>/<copyID>.ics and returns its path, which is
// the ID the Reader gives the same event. The write is unconditional: the name is the opaque copy
// ID, so a resource of that name is the copy of an earlier try, and a repeated Create after a lost
// answer replaces it instead of failing.
func (p *Provider) Create(ctx context.Context, cred connector.Credential, calendarID, copyID string, c connector.Copy) (string, error) {
	return p.put(ctx, cred, calendarID, copyID, c, nil)
}

// Update replaces the copy. It sends If-Match: *, so a resource that is gone is not created again
// but answers CodeNotFound.
func (p *Provider) Update(ctx context.Context, cred connector.Credential, calendarID, eventID, copyID string, c connector.Copy) error {
	if want, err := resourcePath(calendarID, copyID); err != nil || eventID != want {
		return errors.New("icloud: the event is not the copy")
	}
	_, err := p.put(ctx, cred, calendarID, copyID, c, http.Header{"If-Match": {"*"}})
	return err
}

// Delete removes the copy. A copy that is gone already is no error.
func (p *Provider) Delete(ctx context.Context, cred connector.Credential, calendarID, eventID string) error {
	name, ok := strings.CutPrefix(eventID, calendarID)
	copyID, isICS := strings.CutSuffix(name, ".ics")
	if !ok || !isICS || !validCopyID(copyID) {
		return errors.New("icloud: the event is not a copy")
	}
	loc, err := p.discover(ctx, cred)
	if err != nil {
		return err
	}
	target, err := p.copyURL(loc, calendarID, copyID)
	if err != nil {
		return err
	}
	resp, err := p.do(ctx, cred, request{method: http.MethodDelete, url: target})
	if err != nil {
		return err
	}
	if resp.status == http.StatusNotFound {
		return nil
	}
	return p.statusError(resp)
}

func (p *Provider) put(ctx context.Context, cred connector.Credential, calendarID, copyID string, c connector.Copy, extra http.Header) (string, error) {
	id, err := resourcePath(calendarID, copyID)
	if err != nil {
		return "", err
	}
	body, err := buildCopy(copyID, c, p.Now())
	if err != nil {
		return "", err
	}
	loc, err := p.discover(ctx, cred)
	if err != nil {
		return "", err
	}
	target, err := p.copyURL(loc, calendarID, copyID)
	if err != nil {
		return "", err
	}
	h := http.Header{"Content-Type": {"text/calendar; charset=utf-8"}}
	for k, v := range extra {
		h[k] = v
	}
	resp, err := p.do(ctx, cred, request{method: http.MethodPut, url: target, header: h, body: body})
	if err != nil {
		return "", err
	}
	if resp.status == http.StatusPreconditionFailed && extra.Get("If-Match") != "" {
		// If-Match: * failed: there is no resource.
		return "", &connector.Error{Code: connector.CodeNotFound}
	}
	if err := p.statusError(resp); err != nil {
		return "", err
	}
	return id, nil
}

// resourcePath is the ID of a copy: the path of its resource, as the Reader gives it. A calendar
// ID ends in a slash.
func resourcePath(calendarID, copyID string) (string, error) {
	if !validCopyID(copyID) || !strings.HasSuffix(calendarID, "/") {
		return "", errors.New("icloud: not a copy ID")
	}
	return calendarID + copyID + ".ics", nil
}

func (p *Provider) copyURL(loc location, calendarID, copyID string) (string, error) {
	cal, err := loc.calendarURL(calendarID)
	if err != nil {
		return "", err
	}
	if !strings.HasSuffix(cal.Path, "/") {
		cal.Path += "/"
	}
	cal.Path += copyID + ".ics"
	return cal.String(), nil
}

// validCopyID accepts the opaque ID of a copy: it becomes a file name and a property value.
func validCopyID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, c := range id {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}

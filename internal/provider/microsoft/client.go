// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// request is one call to the Graph API.
type request struct {
	method string
	// path is the part after the API base, with every segment already
	// escaped by segment.
	path  string
	query url.Values
	// ifMatch makes the write conditional on the event's change key.
	ifMatch string
	// prefer is the value of the Prefer header, empty for none.
	prefer string
	// body is marshalled as JSON when set.
	body any
}

// response is one answer, with its bounded body read.
type response struct {
	status int
	header http.Header
	body   []byte
}

// segment escapes one path segment. A Graph id is a long opaque string
// with characters such as "=" and "-", and an event id is whatever
// EventIDOf was reversed from, so neither goes into a path as it is.
func segment(s string) string { return url.PathEscape(s) }

// followLink turns an absolute link a response handed back, such as an
// @odata.nextLink, into a request for the same resource. It refuses any
// link that does not name the API host over HTTPS, because the request
// carries the bearer token and a response must not be able to aim it
// somewhere else. Only the path and the query survive, so the request is
// built from this package's own base.
//
// The path must be clean already: a link with a "." or ".." segment, written
// plainly or percent encoded, a double slash or an encoded separator is
// refused instead of normalised. The server could resolve such a path to
// another API version than the prefix check saw. The prefix is checked on the
// escaped path too, the one the request is built from, so an encoded version
// character is refused as well.
func followLink(link string) (request, error) {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || u.Host != apiHost || u.User != nil ||
		!strings.HasPrefix(u.EscapedPath(), apiPathPrefix+"/") || !cleanPath(u.EscapedPath()) {
		return request{}, fmt.Errorf("microsoft page link does not name the api: %w", ErrServer)
	}

	return request{
		method: http.MethodGet,
		path:   strings.TrimPrefix(u.EscapedPath(), apiPathPrefix),
		query:  u.Query(),
	}, nil
}

// cleanPath reports whether an escaped URL path has no dot segment, no empty
// segment and no segment that hides a separator once percent decoded.
func cleanPath(escaped string) bool {
	segments := strings.Split(strings.TrimPrefix(escaped, "/"), "/")
	for i, seg := range segments {
		decoded, err := url.PathUnescape(seg)
		if err != nil {
			return false
		}

		switch {
		case decoded == "." || decoded == "..":
			return false
		case strings.ContainsAny(decoded, `/\`):
			return false
		case decoded == "" && i != len(segments)-1:
			// An empty segment inside the path is a double slash.
			return false
		}
	}

	return true
}

// do sends a request as the credential and decodes the answer into out
// when out is not nil.
//
// A 401 means the cached access token died early, so it is dropped and the
// request is sent once more with a fresh one. A second 401 is the account
// refusing, and is reported as ErrAuthentication.
func (c *Connector) do(ctx context.Context, mc Credential, req request, out any) error {
	var payload []byte
	if req.body != nil {
		var err error
		if payload, err = json.Marshal(req.body); err != nil {
			return fmt.Errorf("encode microsoft request: %w", err)
		}
	}

	for attempt := 0; ; attempt++ {
		token, err := c.accessTokenFor(ctx, mc)
		if err != nil {
			return err
		}

		res, err := c.roundTrip(ctx, req, token, payload)
		if err != nil {
			return err
		}
		if res.status == http.StatusUnauthorized && attempt == 0 {
			c.invalidate(mc)

			continue
		}
		if res.status >= http.StatusOK && res.status < http.StatusMultipleChoices {
			if out == nil || len(res.body) == 0 {
				return nil
			}
			if err := json.Unmarshal(res.body, out); err != nil {
				return fmt.Errorf("decode microsoft response to %s %s: %w", req.method, endpointName(req.path), ErrServer)
			}

			return nil
		}

		return c.apiError(req, res)
	}
}

// roundTrip performs one HTTP exchange with the API.
func (c *Connector) roundTrip(ctx context.Context, req request, token string, payload []byte) (response, error) {
	target := apiBase + req.path
	if len(req.query) > 0 {
		target += "?" + req.query.Encode()
	}

	var reader io.Reader
	if payload != nil {
		reader = bytes.NewReader(payload)
	}
	hr, err := http.NewRequestWithContext(ctx, req.method, target, reader)
	if err != nil {
		return response{}, fmt.Errorf("build microsoft request: %w", err)
	}
	hr.Header.Set("Authorization", "Bearer "+token)
	hr.Header.Set("Accept", contentJSON)
	if payload != nil {
		hr.Header.Set("Content-Type", contentJSON)
	}
	if req.ifMatch != "" {
		hr.Header.Set("If-Match", req.ifMatch)
	}
	if req.prefer != "" {
		hr.Header.Set("Prefer", req.prefer)
	}

	res, err := c.client.Do(hr)
	if err != nil {
		return response{}, fmt.Errorf("microsoft request %s %s: %w", req.method, endpointName(req.path), withoutURL(err))
	}
	// A failure to close a body that was read tells the caller nothing it can act on.
	defer func() { _ = res.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes))
	if err != nil {
		return response{}, fmt.Errorf("read microsoft response: %w", err)
	}

	return response{status: res.StatusCode, header: res.Header, body: body}, nil
}

// withoutURL drops the request URL from a transport error. The standard
// client wraps every failure in a *url.Error whose text quotes the full URL,
// with the calendar id and any $skiptoken in it, which endpointName keeps out
// of every other message. The cause stays in the chain, so errors.Is and
// errors.As still reach it.
func withoutURL(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		return urlErr.Err
	}

	return err
}

// endpointName names a request for an error message without the calendar
// and event ids in its path, which are the user's data.
func endpointName(path string) string {
	switch {
	case strings.HasPrefix(path, "/me/calendars"):
		return "calendars"
	case strings.HasPrefix(path, "/subscriptions"):
		return "subscriptions"
	case strings.HasPrefix(path, "/me/events"):
		return "events"
	default:
		return "api"
	}
}

// apiErrorBody is the shape of a Graph error.
type apiErrorBody struct {
	Error struct {
		Code string `json:"code"`
	} `json:"error"`
}

// codeOf reads the machine readable code off an error body. The message
// is never read: it can quote the user's data.
func codeOf(body []byte) string {
	var e apiErrorBody
	if json.Unmarshal(body, &e) != nil {
		return ""
	}

	return e.Error.Code
}

// maxRetryAfter bounds a delay a response asks for, so a header that
// names a year does not park a caller for a year.
const maxRetryAfter = time.Hour

// retryAfter reads a Retry-After header, which is either a number of
// seconds or an HTTP date. ok is false where there is none or it does not
// parse.
func retryAfter(h http.Header, now time.Time) (time.Duration, bool) {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0, false
	}

	var d time.Duration
	secs, numErr := strconv.ParseInt(v, 10, 64)
	switch {
	case numErr == nil:
		// A number too large to scale overflows the duration, so the cap
		// is applied to the seconds.
		d = time.Duration(min(secs, int64(maxRetryAfter/time.Second))) * time.Second
	case errors.Is(numErr, strconv.ErrRange) && !strings.HasPrefix(v, "-"):
		d = maxRetryAfter
	default:
		at, err := http.ParseTime(v)
		if err != nil {
			return 0, false
		}
		d = at.Sub(now)
	}

	return min(max(d, 0), maxRetryAfter), true
}

// throttled returns the typed error for an answer that asks the caller to
// slow down, and nil for any other. Graph throttles with 429, and says the
// same with 503 or 504 when it names a Retry-After.
func (c *Connector) throttled(res response) error {
	if res.status == http.StatusTooManyRequests {
		after, _ := retryAfter(res.header, c.now())

		return &RateLimitError{RetryAfter: after}
	}
	if res.status == http.StatusServiceUnavailable || res.status == http.StatusGatewayTimeout {
		if after, ok := retryAfter(res.header, c.now()); ok {
			return &RateLimitError{RetryAfter: after}
		}
	}

	return nil
}

// apiError maps a refused request onto this package's errors. The message
// carries the status and Graph's error code, never its message text, which
// can quote the user's data.
func (c *Connector) apiError(req request, res response) error {
	if limited := c.throttled(res); limited != nil {
		return fmt.Errorf("microsoft %s %s: %w", req.method, endpointName(req.path), limited)
	}

	what := fmt.Sprintf("%s %s answered %d %q", req.method, endpointName(req.path), res.status, codeOf(res.body))

	switch res.status {
	case http.StatusUnauthorized:
		return fmt.Errorf("microsoft %s: %w", what, ErrAuthentication)
	case http.StatusForbidden:
		return fmt.Errorf("microsoft %s: %w", what, ErrForbidden)
	case http.StatusNotFound:
		return fmt.Errorf("microsoft %s: %w", what, ErrNotFound)
	case http.StatusGone:
		return fmt.Errorf("microsoft %s: %w", what, ErrGone)
	case http.StatusConflict, http.StatusPreconditionFailed:
		return fmt.Errorf("microsoft %s: %w", what, ErrConflict)
	default:
		return fmt.Errorf("microsoft %s: %w", what, ErrServer)
	}
}

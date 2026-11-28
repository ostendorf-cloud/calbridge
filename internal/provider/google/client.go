// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package google

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// request is one call to the Calendar API.
type request struct {
	method string
	// path is the part after the API base, with every segment already
	// escaped by segment.
	path  string
	query url.Values
	// ifMatch makes the write conditional on the event's ETag.
	ifMatch string
	// body is marshalled as JSON when set.
	body any
}

// segment escapes one path segment. A Google calendar id carries "@" and
// can carry "#", and an event id is whatever EventIDOf was reversed from,
// so neither goes into a path as it is.
func segment(s string) string { return url.PathEscape(s) }

// do sends a request as the credential and decodes the answer into out
// when out is not nil.
//
// A 401 means the cached access token died early, so it is dropped and the
// request is sent once more with a fresh one. A second 401 is the account
// refusing, and is reported as ErrAuthentication.
func (c *Connector) do(ctx context.Context, gc Credential, req request, out any) error {
	var payload []byte
	if req.body != nil {
		var err error
		if payload, err = json.Marshal(req.body); err != nil {
			return fmt.Errorf("encode google request: %w", err)
		}
	}

	for attempt := 0; ; attempt++ {
		token, err := c.accessTokenFor(ctx, gc)
		if err != nil {
			return err
		}

		status, body, err := c.roundTrip(ctx, req, token, payload)
		if err != nil {
			return err
		}
		if status == http.StatusUnauthorized && attempt == 0 {
			c.forget(gc)

			continue
		}
		if status >= http.StatusOK && status < http.StatusMultipleChoices {
			if out == nil || len(body) == 0 {
				return nil
			}
			if err := json.Unmarshal(body, out); err != nil {
				return fmt.Errorf("decode google response to %s %s: %w", req.method, endpointName(req.path), ErrServer)
			}

			return nil
		}

		return apiError(req, status, body)
	}
}

// roundTrip performs one HTTP exchange with the API.
func (c *Connector) roundTrip(ctx context.Context, req request, token string, payload []byte) (int, []byte, error) {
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
		return 0, nil, fmt.Errorf("build google request: %w", err)
	}
	hr.Header.Set("Authorization", "Bearer "+token)
	hr.Header.Set("Accept", contentJSON)
	if payload != nil {
		hr.Header.Set("Content-Type", contentJSON)
	}
	if req.ifMatch != "" {
		hr.Header.Set("If-Match", req.ifMatch)
	}

	res, err := c.client.Do(hr)
	if err != nil {
		return 0, nil, fmt.Errorf("google request %s %s: %w", req.method, endpointName(req.path), err)
	}
	// A failure to close a body that was read tells the caller nothing it can act on.
	defer func() { _ = res.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes))
	if err != nil {
		return 0, nil, fmt.Errorf("read google response: %w", err)
	}

	return res.StatusCode, body, nil
}

// endpointName names a request for an error message without the calendar
// and event ids in its path, which are the user's data.
func endpointName(path string) string {
	switch {
	case strings.HasPrefix(path, "/users/me/calendarList"):
		return "calendarList"
	case strings.HasPrefix(path, "/channels/stop"):
		return "channels.stop"
	case strings.HasPrefix(path, "/calendars"):
		return "calendars"
	default:
		return "api"
	}
}

// apiErrorBody is the shape of a Calendar API error.
type apiErrorBody struct {
	Error struct {
		Errors []struct {
			Reason string `json:"reason"`
		} `json:"errors"`
	} `json:"error"`
}

// reasonOf reads the first machine readable reason off an error body.
func reasonOf(body []byte) string {
	var e apiErrorBody
	if json.Unmarshal(body, &e) != nil || len(e.Error.Errors) == 0 {
		return ""
	}

	return e.Error.Errors[0].Reason
}

// rateReasons are the 403 reasons Google documents for a quota refusal.
var rateReasons = map[string]bool{
	"rateLimitExceeded":     true,
	"userRateLimitExceeded": true,
	"quotaExceeded":         true,
	"dailyLimitExceeded":    true,
}

// apiError maps a refused request onto this package's errors. The message
// carries the status and Google's reason code, never its message text,
// which can quote the user's data.
func apiError(req request, status int, body []byte) error {
	reason := reasonOf(body)
	what := fmt.Sprintf("%s %s answered %d %q", req.method, endpointName(req.path), status, reason)

	switch {
	case status == http.StatusUnauthorized:
		return fmt.Errorf("google %s: %w", what, ErrAuthentication)
	case status == http.StatusForbidden && rateReasons[reason]:
		return fmt.Errorf("google %s: %w", what, ErrRateLimited)
	case status == http.StatusTooManyRequests:
		return fmt.Errorf("google %s: %w", what, ErrRateLimited)
	case status == http.StatusForbidden:
		return fmt.Errorf("google %s: %w", what, ErrForbidden)
	case status == http.StatusNotFound:
		return fmt.Errorf("google %s: %w", what, ErrNotFound)
	case status == http.StatusGone:
		return fmt.Errorf("google %s: %w", what, ErrGone)
	case status == http.StatusConflict, status == http.StatusPreconditionFailed:
		return fmt.Errorf("google %s: %w", what, ErrConflict)
	default:
		return fmt.Errorf("google %s: %w", what, ErrServer)
	}
}

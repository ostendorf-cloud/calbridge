// SPDX-License-Identifier: Elastic-2.0

package google

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

const (
	maxRetries    = 3
	maxRetryAfter = 60 * time.Second
	baseBackoff   = time.Second
	maxBody       = 32 << 20
)

// apiError is a failed answer of Google. It holds the status, the error code of the token
// endpoint and the reason of the API, and never the message: the message can quote content
// of the person.
type apiError struct {
	status     int
	code       string
	reason     string
	retryAfter time.Duration
}

func (e *apiError) Error() string {
	return fmt.Sprintf("google: status %d", e.status)
}

// gone reports that a sync token is no longer valid.
func (e *apiError) gone() bool { return e.status == http.StatusGone }

// rateLimited reports a 403 that Google sends for too many calls: it is a pause, not a refusal.
func (e *apiError) rateLimited() bool {
	return e.status == http.StatusForbidden && (e.reason == "rateLimitExceeded" || e.reason == "userRateLimitExceeded")
}

// request is one call to Google.
type request struct {
	method string
	url    string
	token  string
	header http.Header
	body   []byte
}

// do sends the request and retries 429, 503, 504 and the rate limit 403. A failed answer is
// an *apiError.
func (p *Provider) do(ctx context.Context, r request) ([]byte, error) {
	var last *apiError
	for attempt := 0; ; attempt++ {
		body, status, header, err := p.send(ctx, r)
		if err != nil {
			return nil, err
		}
		if status >= 200 && status < 300 {
			return body, nil
		}
		last = &apiError{status: status}
		last.code, last.reason = errorFields(body)
		retryAfter, hasHeader := p.parseRetryAfter(header.Get("Retry-After"))
		last.retryAfter = retryAfter
		if !retryable(last) || attempt >= maxRetries {
			return nil, last
		}
		if err := p.Sleep(ctx, p.wait(attempt, retryAfter, hasHeader)); err != nil {
			return nil, fmt.Errorf("wait to retry: %w", err)
		}
	}
}

func retryable(e *apiError) bool {
	return e.status == http.StatusTooManyRequests || e.status == http.StatusServiceUnavailable ||
		e.status == http.StatusGatewayTimeout || e.rateLimited()
}

// wait is the pause before a retry: Retry-After capped, or a jittered backoff.
func (p *Provider) wait(attempt int, retryAfter time.Duration, hasHeader bool) time.Duration {
	if hasHeader {
		return min(max(retryAfter, 0), maxRetryAfter)
	}
	backoff := baseBackoff << attempt
	return min(backoff/2+time.Duration(p.Jitter()*float64(backoff/2)), maxRetryAfter)
}

// parseRetryAfter reads seconds or an HTTP date.
func (p *Provider) parseRetryAfter(v string) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		if n < 0 || n > int64(time.Hour/time.Second) {
			n = int64(time.Hour / time.Second)
		}
		return time.Duration(n) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(t.Sub(p.Now()), 0), true
	}
	return 0, false
}

func (p *Provider) send(ctx context.Context, r request) ([]byte, int, http.Header, error) {
	var body io.Reader
	if r.body != nil {
		body = bytes.NewReader(r.body)
	}
	req, err := http.NewRequestWithContext(ctx, r.method, r.url, body)
	if err != nil {
		return nil, 0, nil, &connector.Error{Code: connector.CodeInvalidResponse}
	}
	for k, v := range r.header {
		req.Header[k] = v
	}
	if r.token != "" {
		req.Header.Set("Authorization", "Bearer "+r.token)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := p.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, nil, fmt.Errorf("call google: %w", ctx.Err())
		}
		// The error of the client holds the URL, which can hold a sync token.
		return nil, 0, nil, &connector.Error{Code: connector.CodeUnavailable}
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, 0, nil, &connector.Error{Code: connector.CodeUnavailable}
	}
	return data, resp.StatusCode, resp.Header, nil
}

// errorFields reads the error of a token answer (`"error": "invalid_grant"`) or of an API
// answer (`"error": {"status": "...", "errors": [{"reason": "..."}]}`). The messages are
// dropped on purpose.
func errorFields(body []byte) (code, reason string) {
	var doc struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &doc) != nil || len(doc.Error) == 0 {
		return "", ""
	}
	var text string
	if json.Unmarshal(doc.Error, &text) == nil {
		return text, ""
	}
	var obj struct {
		Status string `json:"status"`
		Errors []struct {
			Reason string `json:"reason"`
		} `json:"errors"`
	}
	if json.Unmarshal(doc.Error, &obj) != nil {
		return "", ""
	}
	if len(obj.Errors) > 0 {
		reason = obj.Errors[0].Reason
	}
	return obj.Status, reason
}

// toError turns any error of this package into a connector.Error. Errors of the context pass
// through.
func toError(err error) error {
	if err == nil {
		return nil
	}
	var ce *connector.Error
	if errors.As(err, &ce) {
		return err
	}
	var ae *apiError
	if !errors.As(err, &ae) {
		return err
	}
	switch {
	case ae.code == "invalid_grant":
		// The refresh token is expired or revoked. An app in Testing status gets this after 7 days.
		return &connector.Error{Code: connector.CodeReauthorize}
	case ae.code == "invalid_client" || ae.code == "unauthorized_client" || ae.code == "access_denied" || ae.code == "invalid_scope":
		return &connector.Error{Code: connector.CodeForbidden}
	case ae.status == http.StatusUnauthorized:
		return &connector.Error{Code: connector.CodeReauthorize}
	case ae.status == http.StatusTooManyRequests || ae.rateLimited():
		return &connector.Error{Code: connector.CodeThrottled, RetryAfter: ae.retryAfter}
	case ae.status == http.StatusForbidden:
		return &connector.Error{Code: connector.CodeForbidden}
	case ae.status == http.StatusNotFound:
		return &connector.Error{Code: connector.CodeNotFound}
	case ae.status >= 500:
		return &connector.Error{Code: connector.CodeUnavailable}
	default:
		return &connector.Error{Code: connector.CodeInvalidResponse}
	}
}

// getJSON reads one document into v.
func (p *Provider) getJSON(ctx context.Context, token, url string, v any) error {
	body, err := p.do(ctx, request{method: http.MethodGet, url: url, token: token})
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, v); err != nil {
		return &connector.Error{Code: connector.CodeInvalidResponse}
	}
	return nil
}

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

// apiError is a failed answer of Microsoft. It holds the status and the error code and
// never the message: the message can quote content of the person.
type apiError struct {
	status     int
	code       string
	retryAfter time.Duration
}

func (e *apiError) Error() string {
	return fmt.Sprintf("microsoft: status %d", e.status)
}

// gone reports that a delta cursor is no longer valid.
func (e *apiError) gone() bool {
	return e.status == http.StatusGone || e.code == "syncStateNotFound" || e.code == "resyncRequired"
}

// request is one call to Microsoft.
type request struct {
	method string
	url    string
	token  string
	header http.Header
	body   []byte
}

// do sends the request and retries 429, 503 and 504. A failed answer is an *apiError.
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
		last = &apiError{status: status, code: errorCode(body)}
		retryAfter, hasHeader := p.parseRetryAfter(header.Get("Retry-After"))
		last.retryAfter = retryAfter
		if !retryable(status) || attempt >= maxRetries {
			return nil, last
		}
		if err := p.Sleep(ctx, p.wait(attempt, retryAfter, hasHeader)); err != nil {
			return nil, fmt.Errorf("wait to retry: %w", err)
		}
	}
}

func retryable(status int) bool {
	return status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable ||
		status == http.StatusGatewayTimeout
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
			return nil, 0, nil, fmt.Errorf("call microsoft: %w", ctx.Err())
		}
		// The error of the client holds the URL, which can hold a delta token.
		return nil, 0, nil, &connector.Error{Code: connector.CodeUnavailable}
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, 0, nil, &connector.Error{Code: connector.CodeUnavailable}
	}
	return data, resp.StatusCode, resp.Header, nil
}

// errorCode reads error.code of a Graph answer or error of a token answer. The
// message is dropped on purpose.
func errorCode(body []byte) string {
	var doc struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &doc) != nil || len(doc.Error) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(doc.Error, &text) == nil {
		return text
	}
	var obj struct {
		Code string `json:"code"`
	}
	if json.Unmarshal(doc.Error, &obj) == nil {
		return obj.Code
	}
	return ""
}

// toError turns any error of this package into a connector.Error. Errors of the
// context pass through.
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
	case ae.code == "invalid_client" || ae.code == "unauthorized_client" || ae.code == "consent_required":
		return &connector.Error{Code: connector.CodeForbidden}
	case ae.code == "invalid_grant" || ae.code == "interaction_required":
		return &connector.Error{Code: connector.CodeReauthorize}
	case ae.status == http.StatusUnauthorized:
		return &connector.Error{Code: connector.CodeReauthorize}
	case ae.status == http.StatusTooManyRequests:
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

// getJSON reads one Graph document into v.
func (p *Provider) getJSON(ctx context.Context, token, url string, header http.Header, v any) error {
	body, err := p.do(ctx, request{method: http.MethodGet, url: url, token: token, header: header})
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, v); err != nil {
		return &connector.Error{Code: connector.CodeInvalidResponse}
	}
	return nil
}

// sameHost reports whether a link of an answer points at Graph. A link elsewhere would
// carry the token to a third party.
func (p *Provider) sameHost(link string) bool {
	return strings.HasPrefix(link, strings.TrimRight(p.GraphURL, "/")+"/")
}

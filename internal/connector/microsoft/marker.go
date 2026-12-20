// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

// MarkerPropertyID is the single-value extended property that holds the copy ID of
// decision 0002. The GUID is a constant of calbridge: never change it.
const MarkerPropertyID = "String {41cef584-4b71-45d0-baa0-ead5db4428de} Name calbridgeCopyId"

const batchSize = 20

type batchRequest struct {
	ID     string `json:"id"`
	Method string `json:"method"`
	URL    string `json:"url"`
}

type batchResponse struct {
	ID      string            `json:"id"`
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers"`
	Body    struct {
		Properties []struct {
			ID    string `json:"id"`
			Value string `json:"value"`
		} `json:"singleValueExtendedProperties"`
	} `json:"body"`
}

// readMarkers fills Event.Marker of every event. Graph documents no $expand on the
// delta endpoint, so the property is read with JSON batching.
func (p *Provider) readMarkers(ctx context.Context, cred connector.Credential, events []connector.Event) error {
	for start := 0; start < len(events); start += batchSize {
		chunk := events[start:min(start+batchSize, len(events))]
		markers, err := p.batch(ctx, cred, chunk)
		if err != nil {
			return err
		}
		for i := range chunk {
			chunk[i].Marker = markers[i]
		}
	}
	return nil
}

// batch reads the markers of at most batchSize events. A sub-response that is
// throttled is asked again with the same retry rule as a single call.
func (p *Provider) batch(ctx context.Context, cred connector.Credential, events []connector.Event) ([]string, error) {
	filter := url.PathEscape("id eq '" + MarkerPropertyID + "'")
	markers := make([]string, len(events))
	pending := make([]int, len(events))
	for i := range events {
		pending[i] = i
	}
	for attempt := 0; len(pending) > 0; attempt++ {
		reqs := make([]batchRequest, 0, len(pending))
		for _, i := range pending {
			reqs = append(reqs, batchRequest{
				ID: strconv.Itoa(i), Method: http.MethodGet,
				URL: "/me/events/" + url.PathEscape(events[i].ID) +
					"?$select=id&$expand=singleValueExtendedProperties($filter=" + filter + ")",
			})
		}
		payload, err := json.Marshal(map[string]any{"requests": reqs})
		if err != nil {
			return nil, &connector.Error{Code: connector.CodeInvalidResponse}
		}
		body, err := p.do(ctx, request{
			method: http.MethodPost, url: p.graph("/$batch"), token: cred.AccessToken.Reveal(),
			header: http.Header{"Content-Type": {"application/json"}}, body: payload,
		})
		if err != nil {
			return nil, toError(err)
		}
		var answer struct {
			Responses []batchResponse `json:"responses"`
		}
		if json.Unmarshal(body, &answer) != nil {
			return nil, &connector.Error{Code: connector.CodeInvalidResponse}
		}
		var retry []int
		var longest time.Duration
		hasHeader := false
		var throttled *apiError
		for _, r := range answer.Responses {
			i, err := strconv.Atoi(r.ID)
			if err != nil || i < 0 || i >= len(events) {
				return nil, &connector.Error{Code: connector.CodeInvalidResponse}
			}
			switch {
			case r.Status >= 200 && r.Status < 300:
				for _, prop := range r.Body.Properties {
					if prop.ID == MarkerPropertyID {
						markers[i] = prop.Value
					}
				}
			case r.Status == http.StatusNotFound:
				// The event is gone since the pass. The next pass reports it.
			case retryable(r.Status):
				d, ok := p.parseRetryAfter(r.Headers["Retry-After"])
				if ok {
					hasHeader = true
					longest = max(longest, d)
				}
				throttled = &apiError{status: r.Status, retryAfter: longest}
				retry = append(retry, i)
			default:
				return nil, toError(&apiError{status: r.Status})
			}
		}
		if len(retry) == 0 {
			return markers, nil
		}
		if attempt >= maxRetries {
			return nil, toError(throttled)
		}
		if err := p.Sleep(ctx, p.wait(attempt, longest, hasHeader)); err != nil {
			return nil, err
		}
		pending = retry
	}
	return markers, nil
}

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

// readMarkers fills Event.Marker of every event and returns the events that are
// still there. An event that is gone since the pass (404) is left out and its ID is
// returned, so an unread event is never handed over as unmarked. Graph documents no
// $expand on the delta endpoint, so the property is read with JSON batching, in the
// calendar of the event: a shared calendar lives in another mailbox.
func (p *Provider) readMarkers(ctx context.Context, cred connector.Credential, calendarID string, events []connector.Event) ([]connector.Event, []string, error) {
	kept := make([]connector.Event, 0, len(events))
	var gone []string
	for start := 0; start < len(events); start += batchSize {
		chunk := events[start:min(start+batchSize, len(events))]
		markers, missing, err := p.batch(ctx, cred, calendarID, chunk)
		if err != nil {
			return nil, nil, err
		}
		for i := range chunk {
			if missing[i] {
				gone = append(gone, chunk[i].ID)
				continue
			}
			chunk[i].Marker = markers[i]
			kept = append(kept, chunk[i])
		}
	}
	return kept, gone, nil
}

// batch reads the markers of at most batchSize events. A sub-response that is
// throttled is asked again with the same retry rule as a single call. A sub-response
// that is missing or twice in the answer is an invalid response.
func (p *Provider) batch(ctx context.Context, cred connector.Credential, calendarID string, events []connector.Event) ([]string, []bool, error) {
	filter := url.PathEscape("id eq '" + MarkerPropertyID + "'")
	prefix := "/me/calendars/" + url.PathEscape(calendarID) + "/events/"
	markers := make([]string, len(events))
	missing := make([]bool, len(events))
	pending := make([]int, len(events))
	for i := range events {
		pending[i] = i
	}
	for attempt := 0; len(pending) > 0; attempt++ {
		reqs := make([]batchRequest, 0, len(pending))
		for _, i := range pending {
			reqs = append(reqs, batchRequest{
				ID: strconv.Itoa(i), Method: http.MethodGet,
				URL: prefix + url.PathEscape(events[i].ID) +
					"?$select=id&$expand=singleValueExtendedProperties($filter=" + filter + ")",
			})
		}
		payload, err := json.Marshal(map[string]any{"requests": reqs})
		if err != nil {
			return nil, nil, &connector.Error{Code: connector.CodeInvalidResponse}
		}
		body, err := p.do(ctx, request{
			method: http.MethodPost, url: p.graph("/$batch"), token: cred.AccessToken.Reveal(),
			header: http.Header{"Content-Type": {"application/json"}}, body: payload,
		})
		if err != nil {
			return nil, nil, toError(err)
		}
		var answer struct {
			Responses []batchResponse `json:"responses"`
		}
		if json.Unmarshal(body, &answer) != nil {
			return nil, nil, &connector.Error{Code: connector.CodeInvalidResponse}
		}
		var retry []int
		var longest time.Duration
		hasHeader := false
		var throttled *apiError
		seen := map[int]bool{}
		asked := map[int]bool{}
		for _, i := range pending {
			asked[i] = true
		}
		for _, r := range answer.Responses {
			i, err := strconv.Atoi(r.ID)
			if err != nil || !asked[i] || seen[i] {
				return nil, nil, &connector.Error{Code: connector.CodeInvalidResponse}
			}
			seen[i] = true
			switch {
			case r.Status >= 200 && r.Status < 300:
				for _, prop := range r.Body.Properties {
					if prop.ID == MarkerPropertyID {
						markers[i] = prop.Value
					}
				}
			case r.Status == http.StatusNotFound:
				missing[i] = true
			case retryable(r.Status):
				d, ok := p.parseRetryAfter(r.Headers["Retry-After"])
				if ok {
					hasHeader = true
					longest = max(longest, d)
				}
				throttled = &apiError{status: r.Status, retryAfter: longest}
				retry = append(retry, i)
			default:
				return nil, nil, toError(&apiError{status: r.Status})
			}
		}
		if len(seen) != len(pending) {
			// An event without an answer must not pass as an event without a marker.
			return nil, nil, &connector.Error{Code: connector.CodeInvalidResponse}
		}
		if len(retry) == 0 {
			return markers, missing, nil
		}
		if attempt >= maxRetries {
			return nil, nil, toError(throttled)
		}
		if err := p.Sleep(ctx, p.wait(attempt, longest, hasHeader)); err != nil {
			return nil, nil, err
		}
		pending = retry
	}
	return markers, missing, nil
}

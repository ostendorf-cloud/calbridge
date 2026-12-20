// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

func TestMarkerBatches(t *testing.T) {
	t.Parallel()

	const n = 45
	events := make([]connector.Event, n)
	markers := map[string]string{}
	for i := range events {
		events[i].ID = fmt.Sprintf("ev/%d=", i)
		if i%10 == 0 {
			markers[events[i].ID] = fmt.Sprintf("copy-%d", i)
		}
	}
	g := &graphState{markers: markers}
	f := newGraph(t, g)
	events, gone, err := f.p.readMarkers(context.Background(), cred(), "cal-1", events)
	if err != nil || len(gone) != 0 || len(events) != n {
		t.Fatalf("readMarkers: %v, gone %v, %d events", err, gone, len(events))
	}
	if len(g.batches) != 3 || len(g.batches[0]) != 20 || len(g.batches[2]) != 5 {
		sizes := []int{}
		for _, b := range g.batches {
			sizes = append(sizes, len(b))
		}
		t.Fatalf("batch sizes = %v, want [20 20 5]", sizes)
	}
	for i, e := range events {
		want := ""
		if i%10 == 0 {
			want = fmt.Sprintf("copy-%d", i)
		}
		if e.Marker != want {
			t.Errorf("event %d marker = %q, want %q", i, e.Marker, want)
		}
	}
}

func TestMarkerRequestShape(t *testing.T) {
	t.Parallel()

	var got batchRequest
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var in struct {
			Requests []batchRequest `json:"requests"`
		}
		_ = json.Unmarshal(raw, &in)
		got = in.Requests[0]
		_, _ = w.Write([]byte(`{"responses":[{"id":"0","status":200,"body":{"id":"x"}}]}`))
	})
	events := []connector.Event{{ID: "AAA=/b"}}
	if _, _, err := f.p.readMarkers(context.Background(), cred(), "cal/1=", events); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(got.URL)
	if err != nil {
		t.Fatal(err)
	}
	if u.EscapedPath() != "/me/calendars/cal%2F1=/events/AAA=%2Fb" {
		t.Errorf("path = %q", u.EscapedPath())
	}
	if got.Method != "GET" || !strings.Contains(got.URL, "$expand=singleValueExtendedProperties($filter=id%20eq%20%27String%20%7B41cef584-") {
		t.Errorf("request = %+v", got)
	}
}

func TestMarkerBatchRetriesThrottledResponses(t *testing.T) {
	t.Parallel()

	var round atomic.Int32
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var in struct {
			Requests []batchRequest `json:"requests"`
		}
		_ = json.Unmarshal(raw, &in)
		round.Add(1)
		var out []string
		for _, req := range in.Requests {
			if req.ID == "1" && round.Load() == 1 {
				out = append(out, `{"id":"1","status":429,"headers":{"Retry-After":"3"},"body":{}}`)
				continue
			}
			out = append(out, fmt.Sprintf(`{"id":%q,"status":200,"body":{"singleValueExtendedProperties":[{"id":%q,"value":"m%s"}]}}`,
				req.ID, MarkerPropertyID, req.ID))
		}
		_, _ = fmt.Fprintf(w, `{"responses":[%s]}`, strings.Join(out, ","))
	})
	events := []connector.Event{{ID: "a"}, {ID: "b"}}
	events, _, err := f.p.readMarkers(context.Background(), cred(), "cal-1", events)
	if err != nil {
		t.Fatal(err)
	}
	if events[0].Marker != "m0" || events[1].Marker != "m1" {
		t.Errorf("markers = %q, %q", events[0].Marker, events[1].Marker)
	}
	if diff := cmp.Diff([]time.Duration{3 * time.Second}, f.slept()); diff != "" {
		t.Errorf("sleeps (-want +got):\n%s", diff)
	}
}

func TestMarkerBatchGivesUp(t *testing.T) {
	t.Parallel()

	f := newFake(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"responses":[{"id":"0","status":429,"headers":{"Retry-After":"1"},"body":{}}]}`))
	})
	_, _, err := f.p.readMarkers(context.Background(), cred(), "cal-1", []connector.Event{{ID: "a"}})
	if got := code(t, err); got != connector.CodeThrottled {
		t.Errorf("code = %q", got)
	}
	if len(f.slept()) != 3 {
		t.Errorf("sleeps = %v", f.slept())
	}
}

func TestMarkerBatchAnswerGaps(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		responses string
		wantCode  connector.Code
		wantKept  []string
		wantGone  []string
	}{
		{"missing answer", `{"id":"0","status":200,"body":{"id":"a"}}`, connector.CodeInvalidResponse, nil, nil},
		{"duplicate answer", `{"id":"0","status":200,"body":{}},{"id":"0","status":200,"body":{}},{"id":"1","status":200,"body":{}}`, connector.CodeInvalidResponse, nil, nil},
		{"unknown id", `{"id":"0","status":200,"body":{}},{"id":"7","status":200,"body":{}}`, connector.CodeInvalidResponse, nil, nil},
		{"404 leaves the event out", `{"id":"0","status":404,"body":{}},{"id":"1","status":200,"body":{}}`, "", []string{"b"}, []string{"a"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t, func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprintf(w, `{"responses":[%s]}`, tt.responses)
			})
			kept, gone, err := f.p.readMarkers(context.Background(), cred(), "cal-1", []connector.Event{{ID: "a"}, {ID: "b"}})
			if tt.wantCode != "" {
				if got := code(t, err); got != tt.wantCode {
					t.Errorf("code = %q, want %q", got, tt.wantCode)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, e := range kept {
				ids = append(ids, e.ID)
			}
			if diff := cmp.Diff(tt.wantKept, ids); diff != "" {
				t.Errorf("kept (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantGone, gone); diff != "" {
				t.Errorf("gone (-want +got):\n%s", diff)
			}
		})
	}
}

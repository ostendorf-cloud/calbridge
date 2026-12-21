// SPDX-License-Identifier: Elastic-2.0

package google

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestMarkerKeyNeverChanges(t *testing.T) {
	t.Parallel()

	// Copies of an earlier version carry this name. A change would orphan them.
	if MarkerKey != "calbridgeCopyId" {
		t.Errorf("MarkerKey = %q", MarkerKey)
	}
}

func TestMarkerComesFromThePrivateProperties(t *testing.T) {
	t.Parallel()

	var query url.Values
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query()
		_, _ = w.Write([]byte(`{"nextSyncToken":"s","items":[
			{"id":"copy","summary":"x","start":{"dateTime":"2026-12-23T10:00:00Z"},"end":{"dateTime":"2026-12-23T11:00:00Z"},
			 "extendedProperties":{"private":{"calbridgeCopyId":"0192f000-0000-7000-8000-000000000009"},"shared":{"calbridgeCopyId":"wrong"}}},
			{"id":"plain","summary":"y","start":{"dateTime":"2026-12-23T10:00:00Z"},"end":{"dateTime":"2026-12-23T11:00:00Z"},
			 "extendedProperties":{"shared":{"calbridgeCopyId":"wrong"}}},
			{"id":"none","summary":"z","start":{"dateTime":"2026-12-23T10:00:00Z"},"end":{"dateTime":"2026-12-23T11:00:00Z"}}]}`))
	})
	got, err := f.p.Changes(t.Context(), cred(), "cal", nil, testNow)
	if err != nil || len(got.Events) != 3 {
		t.Fatalf("Changes = %+v, %v", got, err)
	}
	if got.Events[0].Marker != "0192f000-0000-7000-8000-000000000009" || got.Events[1].Marker != "" || got.Events[2].Marker != "" {
		t.Errorf("markers = %q, %q, %q", got.Events[0].Marker, got.Events[1].Marker, got.Events[2].Marker)
	}
	// The marker comes in the same response: the fields name the private properties.
	if fields := query.Get("fields"); !strings.Contains(fields, "extendedProperties/private") {
		t.Errorf("fields = %q", fields)
	}
}

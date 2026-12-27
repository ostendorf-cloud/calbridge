// SPDX-License-Identifier: Elastic-2.0

package microsoftstub

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/connector/microsoft"
)

// The connector writes a copy and reads it back with its marker.
func TestTheConnectorWritesAndReadsEvents(t *testing.T) {
	t.Parallel()

	s, _ := newTestStub()
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	s.graphURL = srv.URL + "/v1.0"
	s.access["token"] = "anna@example.org"
	p := microsoft.New(config.Microsoft{Tenant: "common", GraphURL: s.graphURL, LoginURL: srv.URL}, redirect)
	cred := connector.Credential{AccessToken: "token"}
	now := time.Now().UTC().Truncate(time.Hour)
	read := func() []connector.Event {
		t.Helper()
		changes, err := p.Changes(t.Context(), cred, "calendar", nil, now)
		if err != nil {
			t.Fatalf("Changes: %v", err)
		}
		return changes.Events
	}

	want := connector.Copy{
		Title: "Busy", Start: now.Add(time.Hour), End: now.Add(2 * time.Hour), TimeZone: "Europe/Berlin",
		Busy: connector.BusyBusy,
	}
	id, err := p.Create(t.Context(), cred, "calendar", "copy-1", want)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	event := connector.Event{
		ID: id, Title: "Busy", Start: want.Start, End: want.End, TimeZone: "Europe/Berlin",
		Busy: connector.BusyBusy, Marker: "copy-1",
	}
	if diff := cmp.Diff([]connector.Event{event}, read()); diff != "" {
		t.Errorf("after create (-want +got):\n%s", diff)
	}

	want.Title, event.Title = "Changed", "Changed"
	if err := p.Update(t.Context(), cred, "calendar", id, "copy-1", want); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if diff := cmp.Diff([]connector.Event{event}, read()); diff != "" {
		t.Errorf("after update (-want +got):\n%s", diff)
	}

	if err := p.Delete(t.Context(), cred, "calendar", id); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if got := read(); len(got) != 0 {
		t.Errorf("after delete = %+v", got)
	}
	if err := p.Delete(t.Context(), cred, "calendar", id); connector.CodeOf(err) != connector.CodeNotFound {
		t.Errorf("a second delete = %v, want not_found", err)
	}
	if _, err := p.Create(t.Context(), cred, "holidays", "copy-2", want); connector.CodeOf(err) != connector.CodeForbidden {
		t.Errorf("a write to holidays = %v, want forbidden", err)
	}
}

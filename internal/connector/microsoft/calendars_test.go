// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

func TestCalendars(t *testing.T) {
	t.Parallel()

	var f *fake
	f = newFake(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1.0/me":
			_, _ = w.Write([]byte(`{"id":"acct","mail":"Anna@Example.org","userPrincipalName":"anna@corp.example"}`))
		case r.URL.Path == "/v1.0/me/calendars" && r.URL.Query().Get("page") == "":
			if got := r.URL.Query().Get("$select"); got != "id,name,hexColor,canEdit,isDefaultCalendar,owner" {
				t.Errorf("$select = %q", got)
			}
			_, _ = w.Write([]byte(`{"value":[
				{"id":"c1","name":"Calendar","hexColor":"#0078d4","canEdit":true,"owner":{"address":"anna@example.org"}},
				{"id":"c2","name":"Team","hexColor":"","canEdit":true,"isDefaultCalendar":true,"owner":{"address":"team@example.org"}}
			],"@odata.nextLink":"` + f.srv.URL + `/v1.0/me/calendars?page=2"}`))
		case r.URL.Path == "/v1.0/me/calendars":
			_, _ = w.Write([]byte(`{"value":[{"id":"c3","name":"Holidays","canEdit":false,"owner":{"address":"x@example.org"}}]}`))
		default:
			t.Errorf("unexpected %s", r.URL)
		}
	})
	got, err := f.p.Calendars(context.Background(), cred())
	if err != nil {
		t.Fatalf("Calendars: %v", err)
	}
	want := []connector.Calendar{
		{ID: "c2", Name: "Team", Role: connector.RoleWriter},
		{ID: "c1", Name: "Calendar", Color: "#0078d4", Role: connector.RoleOwner},
		{ID: "c3", Name: "Holidays", Role: connector.RoleReader},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("calendars (-want +got):\n%s", diff)
	}
}

func TestCalendarsRefuseForeignNextLink(t *testing.T) {
	t.Parallel()

	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1.0/me" {
			_, _ = w.Write([]byte(`{"id":"acct","mail":"a@example.org"}`))
			return
		}
		_, _ = w.Write([]byte(`{"value":[],"@odata.nextLink":"https://evil.example/steal"}`))
	})
	_, err := f.p.Calendars(context.Background(), cred())
	if got := code(t, err); got != connector.CodeInvalidResponse {
		t.Errorf("code = %q", got)
	}
}

func TestIncompleteList(t *testing.T) {
	t.Parallel()
	for _, second := range []bool{false, true} {
		var f *fake
		f = newFake(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1.0/me" {
				_, _ = w.Write([]byte(`{"id":"acct","mail":"a@example.org"}`))
				return
			}
			if second && r.URL.Query().Get("page") == "" {
				_, _ = w.Write([]byte(`{"value":[{"id":"a"}],"@odata.nextLink":"` + f.srv.URL + `/v1.0/me/calendars?page=2"}`))
				return
			}
			_, _ = w.Write([]byte(`{}`))
		})
		got, err := f.p.Calendars(t.Context(), cred())
		if len(got) != 0 || code(t, err) != connector.CodeInvalidResponse {
			t.Fatalf("second=%v: %v, %v", second, got, err)
		}
	}
}

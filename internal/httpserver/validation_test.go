// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
)

func TestConnectionCreateFields(t *testing.T) {
	t.Parallel()
	spec, err := gen.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	validate, err := validationMiddleware(spec)
	if err != nil {
		t.Fatal(err)
	}
	h := validate(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("accepted invalid request") }))
	const source = `"source_calendar_id":"01940000-0000-7000-8000-000000000001"`
	const target = `"target_calendar_id":"01940000-0000-7000-8000-000000000002"`
	const share = `"share_id":"01940000-0000-7000-8000-000000000003"`
	const local = source + "," + target
	for _, tc := range []struct {
		body string
		want []gen.FieldError
	}{
		{local, []gen.FieldError{{Field: "level", Code: gen.Required}}},
		{local + `,"level":"other"`, []gen.FieldError{{Field: "level", Code: gen.InvalidFormat}}},
		{source + `,"level":"busy"`, []gen.FieldError{{Field: "target_calendar_id", Code: gen.Required}}},
		{local + `,"level":"busy","levl":"busy"`, []gen.FieldError{{Field: "levl", Code: gen.InvalidFormat}}},
		{local + `,"level":"busy","rules":[{"match":{"zz":true}}]`, []gen.FieldError{{Field: "rules[0].match.zz", Code: gen.InvalidFormat}, {Field: "rules[0].action", Code: gen.Required}}},
		{share, []gen.FieldError{{Field: "target_calendar_id", Code: gen.Required}}},
		{`"share_id":"bad",` + target, []gen.FieldError{{Field: "share_id", Code: gen.InvalidFormat}}},
		{share + "," + local + `,"level":"busy"`, []gen.FieldError{{Field: "source_calendar_id", Code: gen.InvalidFormat}, {Field: "level", Code: gen.InvalidFormat}}},
	} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/connections", strings.NewReader("{"+tc.body+"}"))
		req.Pattern = "POST /v1/connections"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var got struct {
			Errors []gen.FieldError `json:"errors"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if rec.Code != 400 || len(got.Errors) != len(tc.want) {
			t.Errorf("%s: %s", tc.body, rec.Body.String())
			continue
		}
		for _, f := range tc.want {
			if !slices.Contains(got.Errors, f) {
				t.Errorf("%s: missing %+v in %+v", tc.body, f, got.Errors)
			}
		}
	}
}

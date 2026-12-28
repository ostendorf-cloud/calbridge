// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/problem"
)

// validationMiddleware checks a request against the schemas of the contract:
// path and query parameters, and the body. The router attaches it to every
// operation, so it runs for exactly the requests the router serves. The
// operation comes from the pattern the router matched, so a HEAD request is
// checked like the GET it is served by. It fails closed: a request that
// matches no operation of the contract is answered with not found, never
// passed on.
func validationMiddleware(spec *openapi3.T) (Middleware, error) {
	forbidUnknownProperties(spec)
	router, err := legacy.NewRouter(spec)
	if err != nil {
		return nil, err
	}
	opts := &openapi3filter.Options{
		MultiError: true,
		// Sign-in is not checked here. The session middleware does that.
		AuthenticationFunc: openapi3filter.NoopAuthenticationFunc,
		SchemaValidationOptions: []openapi3.SchemaValidationOption{
			// Values stay out of the error text, and the IDs of the contract are checked.
			openapi3.DisableSchemaErrorDetails(),
			openapi3.WithStringFormatValidator("uuid", openapi3.NewRegexpFormatValidator(openapi3.FormatOfStringForUUIDOfRFC9562)),
		},
	}
	// A body that is no JSON, like the YAML of an import, is text for the
	// handler to parse. The schema describes the text, not the document in it.
	textOpts := *opts
	textOpts.ExcludeRequestBody = true
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			method, _, ok := strings.Cut(r.Pattern, " ")
			if !ok {
				WriteProblem(w, r, ErrInternal.WithCause(errors.New("validation: the request has no matched pattern")))
				return
			}
			// Look the operation up under the method of the pattern, then restore it.
			served := r.Method
			r.Method = method
			route, params, err := router.FindRoute(r)
			if err != nil {
				r.Method = served
				WriteProblem(w, r, ErrNotFound.WithCause(errors.New("validation: the matched route is not in the contract")))
				return
			}
			use := opts
			if hasTextBody(route.Operation) {
				use = &textOpts
			}
			err = openapi3filter.ValidateRequest(r.Context(), &openapi3filter.RequestValidationInput{
				Request: r, PathParams: params, Route: route, Options: use,
			})
			r.Method = served
			if err != nil {
				WriteProblem(w, r, validationProblem(err))
				return
			}
			next.ServeHTTP(w, r)
		})
	}, nil
}

var _ routers.Router = (*legacy.Router)(nil)

// validationProblem turns a validation failure into a Problem. Text of the
// library stays in the cause. The answer names fields and codes only.
func validationProblem(err error) *Error {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return ErrPayloadTooLarge.WithCause(err)
	}

	e := validationProblemFields(err)
	// The log gets the fields and codes. The text of the library can quote
	// request values.
	if len(e.Fields) > 0 {
		parts := make([]string, 0, len(e.Fields))
		for _, f := range e.Fields {
			parts = append(parts, f.Field+":"+string(f.Code))
		}
		e.Err = errors.New("validation failed: " + strings.Join(parts, ", "))
	} else {
		e.Err = fmt.Errorf("validation failed: the request could not be read (%T)", err)
	}
	return e
}

func validationProblemFields(err error) *Error {
	e := ErrValidation.WithCause(nil)
	var reqErr *openapi3filter.RequestError
	if !errors.As(err, &reqErr) {
		var multi openapi3.MultiError
		if errors.As(err, &multi) {
			for _, item := range multi {
				e.Fields = append(e.Fields, problem.SchemaFields(item)...)
			}
		}
		if len(e.Fields) == 0 {
			e.Detail = "The request could not be read."
		}
		return e
	}

	switch {
	case reqErr.Parameter != nil:
		e.Fields = parameterFields(reqErr)
	case reqErr.RequestBody != nil:
		e.Fields = bodyFields(reqErr)
	}
	if len(e.Fields) == 0 {
		e.Detail = "The request could not be read."
	}
	return e
}

func parameterFields(reqErr *openapi3filter.RequestError) []gen.FieldError {
	name := reqErr.Parameter.Name
	var fields []gen.FieldError
	for _, se := range problem.SchemaErrors(reqErr.Err) {
		fields = append(fields, gen.FieldError{Field: name, Code: problem.FieldCode(se.SchemaField)})
	}
	if len(fields) == 0 {
		code := gen.InvalidFormat
		if mentionsRequired(reqErr) {
			code = gen.Required
		}
		fields = append(fields, gen.FieldError{Field: name, Code: code})
	}
	return problem.Dedupe(fields)
}

func bodyFields(reqErr *openapi3filter.RequestError) []gen.FieldError {
	var fields []gen.FieldError
	for _, se := range problem.SchemaErrors(reqErr.Err) {
		fields = append(fields, problem.SchemaFields(connectionVariantError(se))...)
	}
	if len(fields) == 0 {
		code := gen.InvalidFormat
		// An empty body is a missing body.
		if mentionsRequired(reqErr) || errors.Is(reqErr.Err, io.EOF) {
			code = gen.Required
		}
		fields = append(fields, gen.FieldError{Field: "body", Code: code})
	}
	return problem.Dedupe(fields)
}

// connectionVariantError selects the errors already collected by oneOf.
// Presence of share_id selects the shared form even when its value is invalid.
func connectionVariantError(se *openapi3.SchemaError) error {
	if se.SchemaField != "oneOf" || se.Schema == nil {
		return se
	}
	body, ok := se.Value.(map[string]any)
	var variants openapi3.MultiError
	if !ok || !errors.As(se.Origin, &variants) || len(variants) != len(se.Schema.OneOf) {
		return se
	}
	ref := "#/components/schemas/LocalConnectionCreate"
	if _, shared := body["share_id"]; shared {
		ref = "#/components/schemas/SharedConnectionCreate"
	}
	for i, variant := range se.Schema.OneOf {
		if variant.Ref == ref {
			return variants[i]
		}
	}
	return se
}

// mentionsRequired reports whether the library says a value is missing. The
// text is only read here, never sent.
func mentionsRequired(reqErr *openapi3filter.RequestError) bool {
	text := reqErr.Reason
	if reqErr.Err != nil {
		text += " " + reqErr.Err.Error()
	}
	return strings.Contains(text, "required") || strings.Contains(text, "missing")
}

// hasTextBody reports whether the operation takes a body that is not JSON.
func hasTextBody(op *openapi3.Operation) bool {
	if op == nil || op.RequestBody == nil || op.RequestBody.Value == nil {
		return false
	}
	for mediaType := range op.RequestBody.Value.Content {
		if strings.Contains(mediaType, "json") {
			return false
		}
	}
	return len(op.RequestBody.Value.Content) > 0
}

// forbidUnknownProperties makes every object in a request body refuse
// properties its schema does not name, so a typo is an error and not silence.
// It changes only the copy of the contract that the validation uses.
func forbidUnknownProperties(spec *openapi3.T) {
	seen := map[*openapi3.Schema]bool{}
	var walk func(ref *openapi3.SchemaRef)
	walk = func(ref *openapi3.SchemaRef) {
		if ref == nil || ref.Value == nil || seen[ref.Value] {
			return
		}
		s := ref.Value
		seen[s] = true
		combined := len(s.AllOf) > 0 || len(s.OneOf) > 0 || len(s.AnyOf) > 0
		if s.Type.Is("object") && len(s.Properties) > 0 && !combined &&
			s.AdditionalProperties.Has == nil && s.AdditionalProperties.Schema == nil {
			no := false
			s.AdditionalProperties.Has = &no
		}
		for _, p := range s.Properties {
			walk(p)
		}
		walk(s.Items)
	}
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			if op.RequestBody == nil || op.RequestBody.Value == nil {
				continue
			}
			for _, content := range op.RequestBody.Value.Content {
				walk(content.Schema)
			}
		}
	}
}

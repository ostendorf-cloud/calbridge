// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/problem"
)

// ProblemContentType is the media type of every error answer.
const ProblemContentType = "application/problem+json"

// StatusByCode is the table of statuses per error code. It lives in package problem.
var StatusByCode = problem.StatusByCode

// Error is the error of a handler. It lives in package problem.
type Error = problem.Error

// The errors the edge answers with.
var (
	ErrNotImplemented   = problem.ErrNotImplemented
	ErrNotFound         = problem.ErrNotFound
	ErrLastIdentity     = problem.ErrLastIdentity
	ErrIdentityInUse    = problem.ErrIdentityInUse
	ErrSigninFailed     = problem.ErrSigninFailed
	ErrPasskeyInvalid   = problem.ErrPasskeyInvalid
	ErrUnauthenticated  = problem.ErrUnauthenticated
	ErrRateLimited      = problem.ErrRateLimited
	ErrForbidden        = problem.ErrForbidden
	ErrMethodNotAllowed = problem.ErrMethodNotAllowed
	ErrOriginNotAllowed = problem.ErrOriginNotAllowed
	ErrHostNotAllowed   = problem.ErrHostNotAllowed
	ErrPayloadTooLarge  = problem.ErrPayloadTooLarge
	ErrServiceNotReady  = problem.ErrServiceNotReady
	ErrInternal         = problem.ErrInternal
	ErrValidation       = problem.ErrValidation
)

// ProblemFrom builds the answer for an error. An error that is not an *Error
// becomes a generic internal error: its text never leaves the server.
func ProblemFrom(err error) gen.Problem {
	var e *Error
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &e):
	case errors.As(err, &tooLarge):
		e = ErrPayloadTooLarge
	default:
		e = ErrInternal
	}

	status := e.Status
	if status == 0 {
		status = StatusByCode[e.Code]
	}
	if status == 0 {
		status = http.StatusInternalServerError
	}
	p := gen.Problem{Type: "about:blank", Title: e.Title, Status: status, Code: e.Code}
	if e.Detail != "" {
		p.Detail = &e.Detail
	}
	if e.Limit != "" {
		limit := e.Limit
		p.Limit = &limit
	}
	if len(e.Fields) > 0 {
		p.Errors = &e.Fields
	}
	return p
}

// WriteProblem is the one place that writes an error answer. It hands the
// cause to the request log line, which is written once per request.
func WriteProblem(w http.ResponseWriter, r *http.Request, err error) {
	p := ProblemFrom(err)
	if st := stateFrom(r.Context()); st != nil && !errors.Is(err, ErrNotImplemented) {
		st.err = err
	}

	body, mErr := json.Marshal(p)
	if mErr != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	var e *Error
	if errors.As(err, &e) {
		for k, v := range e.Header {
			w.Header()[k] = v
		}
	}
	w.Header().Set("Content-Type", ProblemContentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(p.Status)
	_, _ = w.Write(body)
}

// requestError answers a request the generated code could not decode. The
// cause goes to the log, never into the answer.
func requestError(w http.ResponseWriter, r *http.Request, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		WriteProblem(w, r, ErrPayloadTooLarge.WithCause(err))
		return
	}
	e := *ErrValidation
	var invalid *gen.InvalidParamFormatError
	var required *gen.RequiredParamError
	var requiredHeader *gen.RequiredHeaderError
	var unmarshal *gen.UnmarshalingParamError
	var tooMany *gen.TooManyValuesForParamError
	switch {
	case errors.As(err, &invalid):
		e.Fields = []gen.FieldError{{Field: invalid.ParamName, Code: gen.InvalidFormat}}
	case errors.As(err, &unmarshal):
		e.Fields = []gen.FieldError{{Field: unmarshal.ParamName, Code: gen.InvalidFormat}}
	case errors.As(err, &tooMany):
		e.Fields = []gen.FieldError{{Field: tooMany.ParamName, Code: gen.InvalidFormat}}
	case errors.As(err, &required):
		e.Fields = []gen.FieldError{{Field: required.ParamName, Code: gen.Required}}
	case errors.As(err, &requiredHeader):
		e.Fields = []gen.FieldError{{Field: requiredHeader.ParamName, Code: gen.Required}}
	default:
		e.Detail = "The request could not be read."
	}
	// The text of the decoder can quote request values: log the type only.
	e.Err = fmt.Errorf("request could not be decoded (%T)", err)
	if len(e.Fields) > 0 {
		e.Err = fmt.Errorf("request could not be decoded: %s:%s", e.Fields[0].Field, e.Fields[0].Code)
	}
	WriteProblem(w, r, &e)
}

// requestState carries what the request log line needs from deeper layers.
type requestState struct {
	err error
}

func stateFrom(ctx context.Context) *requestState {
	st, _ := ctx.Value(keyState).(*requestState)
	return st
}

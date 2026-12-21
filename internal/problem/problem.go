// SPDX-License-Identifier: Elastic-2.0

// Package problem holds the error a handler returns for the HTTP edge. The
// edge turns it into an application/problem+json answer with a stable code.
package problem

import (
	"net/http"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
)

// StatusByCode is the one table of HTTP statuses for the error codes of the
// contract. a test keeps it in step with the contract.
var StatusByCode = map[gen.ErrorCode]int{
	gen.Unauthenticated:   http.StatusUnauthorized,
	gen.OriginNotAllowed:  http.StatusForbidden,
	gen.Forbidden:         http.StatusForbidden,
	gen.NotFound:          http.StatusNotFound,
	gen.ValidationFailed:  http.StatusBadRequest,
	gen.Conflict:          http.StatusConflict,
	gen.InvalidState:      http.StatusConflict,
	gen.LastIdentity:      http.StatusConflict,
	gen.PayloadTooLarge:   http.StatusRequestEntityTooLarge,
	gen.RateLimited:       http.StatusTooManyRequests,
	gen.ShareTokenInvalid: http.StatusBadRequest,
	gen.ShareLimitReached: http.StatusTooManyRequests,

	gen.IcloudCredentialRejected: http.StatusUnprocessableEntity,
	gen.IcloudAccountMismatch:    http.StatusConflict,
	gen.ProviderUnavailable:      http.StatusBadGateway,
	gen.Internal:                 http.StatusInternalServerError,
}

// Error is an error with a stable code. A handler returns it, and the edge
// turns it into the answer.
type Error struct {
	// Code is the stable, machine readable code from the contract.
	Code gen.ErrorCode
	// Status overrides the status of the code when it is not zero.
	Status int
	// Title is a short, fixed text. It never holds internal details.
	Title string
	// Detail is an optional fixed text for the person, safe to show.
	Detail string
	// Fields lists the fields that failed validation.
	Fields []gen.FieldError
	// Limit names the limit of sharing that stopped the action, for share_limit_reached.
	Limit gen.ShareLimit
	// Header holds extra response headers, for example Allow.
	Header http.Header
	// Err is the cause. It is logged and never sent.
	Err error
}

// Error implements the error interface.
func (e *Error) Error() string {
	if e.Err != nil {
		return string(e.Code) + ": " + e.Title + ": " + e.Err.Error()
	}
	return string(e.Code) + ": " + e.Title
}

// Unwrap returns the cause.
func (e *Error) Unwrap() error { return e.Err }

// WithCause returns a copy of e that carries err as its cause.
func (e *Error) WithCause(err error) *Error {
	c := *e
	c.Err = err
	return &c
}

// The errors the edge and the handlers answer with.
var (
	ErrNotImplemented   = &Error{Code: gen.Internal, Status: http.StatusNotImplemented, Title: "This operation is not implemented yet"}
	ErrUnauthenticated  = &Error{Code: gen.Unauthenticated, Title: "A sign-in is required"}
	ErrRateLimited      = &Error{Code: gen.RateLimited, Title: "Too many requests"}
	ErrForbidden        = &Error{Code: gen.Forbidden, Title: "This action is not allowed"}
	ErrNotFound         = &Error{Code: gen.NotFound, Title: "The resource does not exist"}
	ErrMethodNotAllowed = &Error{Code: gen.NotFound, Status: http.StatusMethodNotAllowed, Title: "The method is not allowed for this resource"}
	ErrOriginNotAllowed = &Error{Code: gen.OriginNotAllowed, Title: "The origin is not allowed"}
	ErrHostNotAllowed   = &Error{Code: gen.ValidationFailed, Status: http.StatusMisdirectedRequest, Title: "The host is not allowed"}
	ErrPayloadTooLarge  = &Error{Code: gen.PayloadTooLarge, Title: "The request body is too large"}
	ErrServiceNotReady  = &Error{Code: gen.Internal, Status: http.StatusServiceUnavailable, Title: "The service is not ready"}
	ErrInternal         = &Error{Code: gen.Internal, Title: "The server failed to handle the request"}
	ErrValidation       = &Error{Code: gen.ValidationFailed, Title: "The request is not valid"}
	ErrConflict         = &Error{Code: gen.Conflict, Title: "The resource changed in the meantime"}
	ErrLastIdentity     = &Error{Code: gen.LastIdentity, Title: "The last identity of an account cannot be removed"}
	ErrInvalidState     = &Error{Code: gen.InvalidState, Title: "The action is not valid in the current state"}
	ErrShareTokenBad    = &Error{Code: gen.ShareTokenInvalid, Title: "The link of the share does not work"}
	ErrShareLimit       = &Error{Code: gen.ShareLimitReached, Title: "A limit of sharing is reached"}
)

// Invalid builds a validation error that names fields.
func Invalid(fields ...gen.FieldError) *Error {
	e := *ErrValidation
	e.Fields = fields
	return &e
}

// Field builds one field error.
func Field(field string, code gen.FieldErrorCode) gen.FieldError {
	return gen.FieldError{Field: field, Code: code}
}

// FieldWithDetail builds one field error with a detail, for example the name
// that was not found.
func FieldWithDetail(field string, code gen.FieldErrorCode, detail string) gen.FieldError {
	return gen.FieldError{Field: field, Code: code, Detail: &detail}
}

// Conflict builds a conflict with a fixed title.
func Conflict(title string) *Error {
	e := *ErrConflict
	e.Title = title
	return &e
}

// InvalidState builds an invalid state error with a fixed title.
func InvalidState(title string) *Error {
	e := *ErrInvalidState
	e.Title = title
	return &e
}

// SPDX-License-Identifier: Elastic-2.0

// Package problem holds the error a handler returns for the HTTP edge. The
// edge turns it into an application/problem+json answer with a stable code.
package problem

import (
	"net/http"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/brand"
)

// StatusByCode is the one table of HTTP statuses for the error codes of the
// contract. a test keeps it in step with the contract.
var StatusByCode = map[gen.ErrorCode]int{
	gen.ErrorCodeUnauthenticated:   http.StatusUnauthorized,
	gen.ErrorCodeOriginNotAllowed:  http.StatusForbidden,
	gen.ErrorCodeForbidden:         http.StatusForbidden,
	gen.ErrorCodeNotFound:          http.StatusNotFound,
	gen.ErrorCodeValidationFailed:  http.StatusBadRequest,
	gen.ErrorCodeConflict:          http.StatusConflict,
	gen.ErrorCodeInvalidState:      http.StatusConflict,
	gen.ErrorCodeGrantInUse:        http.StatusConflict,
	gen.ErrorCodeCalendarGone:      http.StatusConflict,
	gen.ErrorCodeCalendarInUse:     http.StatusConflict,
	gen.ErrorCodeLastIdentity:      http.StatusConflict,
	gen.ErrorCodeIdentityInUse:     http.StatusConflict,
	gen.ErrorCodeSigninFailed:      http.StatusUnauthorized,
	gen.ErrorCodePasskeyInvalid:    http.StatusBadRequest,
	gen.ErrorCodePayloadTooLarge:   http.StatusRequestEntityTooLarge,
	gen.ErrorCodeRateLimited:       http.StatusTooManyRequests,
	gen.ErrorCodeShareTokenInvalid: http.StatusBadRequest,
	gen.ErrorCodeShareLimitReached: http.StatusTooManyRequests,
	gen.ErrorCodeNotImplemented:    http.StatusNotImplemented,

	gen.ErrorCodeConnectionExists:       http.StatusConflict,
	gen.ErrorCodeConnectionLimitReached: http.StatusTooManyRequests,
	gen.ErrorCodeTargetNotWritable:      http.StatusConflict,

	gen.ErrorCodeIcloudCredentialRejected: http.StatusUnprocessableEntity,
	gen.ErrorCodeIcloudAccountMismatch:    http.StatusConflict,
	gen.ErrorCodeProviderUnavailable:      http.StatusBadGateway,
	gen.ErrorCodeInternal:                 http.StatusInternalServerError,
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
	ErrNotImplemented   = &Error{Code: gen.ErrorCodeNotImplemented, Status: http.StatusNotImplemented, Title: "This operation is not implemented yet"}
	ErrUnauthenticated  = &Error{Code: gen.ErrorCodeUnauthenticated, Title: "A sign-in is required"}
	ErrRateLimited      = &Error{Code: gen.ErrorCodeRateLimited, Title: "Too many requests"}
	ErrForbidden        = &Error{Code: gen.ErrorCodeForbidden, Title: "This action is not allowed"}
	ErrNotFound         = &Error{Code: gen.ErrorCodeNotFound, Title: "The resource does not exist"}
	ErrMethodNotAllowed = &Error{Code: gen.ErrorCodeNotFound, Status: http.StatusMethodNotAllowed, Title: "The method is not allowed for this resource"}
	ErrOriginNotAllowed = &Error{Code: gen.ErrorCodeOriginNotAllowed, Title: "The origin is not allowed"}
	ErrHostNotAllowed   = &Error{Code: gen.ErrorCodeValidationFailed, Status: http.StatusMisdirectedRequest, Title: "The host is not allowed"}
	ErrPayloadTooLarge  = &Error{Code: gen.ErrorCodePayloadTooLarge, Title: "The request body is too large"}
	ErrServiceNotReady  = &Error{Code: gen.ErrorCodeInternal, Status: http.StatusServiceUnavailable, Title: "The service is not ready"}
	ErrInternal         = &Error{Code: gen.ErrorCodeInternal, Title: "The server failed to handle the request"}
	ErrValidation       = &Error{Code: gen.ErrorCodeValidationFailed, Title: "The request is not valid"}
	ErrConflict         = &Error{Code: gen.ErrorCodeConflict, Title: "The resource changed in the meantime"}
	ErrLastIdentity     = &Error{Code: gen.ErrorCodeLastIdentity, Title: "The last identity of an account cannot be removed"}
	ErrIdentityInUse    = &Error{Code: gen.ErrorCodeIdentityInUse, Title: "The passkey belongs to an account already"}
	ErrSigninFailed     = &Error{Code: gen.ErrorCodeSigninFailed, Title: "The sign-in failed"}
	ErrPasskeyInvalid   = &Error{Code: gen.ErrorCodePasskeyInvalid, Title: "The passkey could not be added"}
	ErrInvalidState     = &Error{Code: gen.ErrorCodeInvalidState, Title: "The action is not valid in the current state"}
	ErrShareTokenBad    = &Error{Code: gen.ErrorCodeShareTokenInvalid, Title: "The link of the share does not work"}
	ErrShareLimit       = &Error{Code: gen.ErrorCodeShareLimitReached, Title: "A limit of sharing is reached"}

	ErrConnectionExists  = &Error{Code: gen.ErrorCodeConnectionExists, Title: "There is a connection in this direction already"}
	ErrConnectionLimit   = &Error{Code: gen.ErrorCodeConnectionLimitReached, Title: "The limit of connections is reached"}
	ErrTargetNotWritable = &Error{Code: gen.ErrorCodeTargetNotWritable, Title: brand.Name + " cannot write the target calendar"}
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

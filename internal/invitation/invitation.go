// SPDX-License-Identifier: Elastic-2.0

// Package invitation is the model of invitations. An operator creates an invitation for one
// e-mail address and hands the link over. The sign-in redeems it once: the redemption creates
// the account, its personal organization and the owner membership.
//
// Only the SHA-256 hash of a token is stored. A token is shown once, when it is created.
package invitation

import (
	"errors"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	// DefaultTTL is how long an invitation is valid when the operator names no time.
	DefaultTTL = 14 * 24 * time.Hour
	// MaxTTL is the longest time an invitation can be valid.
	MaxTTL = 90 * 24 * time.Hour

	maxEmailLength = 254

	// DefaultLocale is the language of an account that names none.
	DefaultLocale = "de"
)

// The errors of an invitation. The sign-in maps them to answers. A revoked invitation and
// an unknown one are both ErrInvalid, so a person learns nothing about which tokens exist.
var (
	ErrInvalid       = errors.New("invitation: invalid")
	ErrExpired       = errors.New("invitation: expired")
	ErrUsed          = errors.New("invitation: already used")
	ErrEmailMismatch = errors.New("invitation: e-mail does not match")
	// ErrNotFound is the error of an operation on an invitation ID that does not exist.
	ErrNotFound = errors.New("invitation: not found")
	// ErrEmail is the error of an address that is not one.
	ErrEmail = errors.New("invitation: not an e-mail address")
	// ErrTTL is the error of a time to live outside the bounds.
	ErrTTL = errors.New("invitation: the time to live is out of range")
	// ErrNote is the error of a note that is too long or not text.
	ErrNote = errors.New("invitation: the note is not valid")
)

// State is where an invitation stands.
type State string

// The states of an invitation.
const (
	StatePending State = "pending"
	StateUsed    State = "used"
	StateRevoked State = "revoked"
	StateExpired State = "expired"
)

// Invitation is an invitation as the operator sees it. It never holds the token.
type Invitation struct {
	ID              uuid.UUID
	Email           string
	Note            string
	ExpiresAt       time.Time
	UsedAt          *time.Time
	UsedByAccountID *uuid.UUID
	RevokedAt       *time.Time
	CreatedAt       time.Time
}

// State returns the state at the time now. A used invitation stays used, a revoked one
// stays revoked.
func (i Invitation) State(now time.Time) State {
	switch {
	case i.UsedAt != nil:
		return StateUsed
	case i.RevokedAt != nil:
		return StateRevoked
	case !now.Before(i.ExpiresAt):
		return StateExpired
	default:
		return StatePending
	}
}

// Created is a new invitation with its token. The token is not stored and cannot be read again.
type Created struct {
	Invitation
	Token string
}

// NormalizeEmail trims an address, sets it to lower case and checks it. It accepts a bare
// address like name@example.org and refuses a name in front of it.
func NormalizeEmail(text string) (string, error) {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == "" || len(text) > maxEmailLength {
		return "", ErrEmail
	}
	addr, err := mail.ParseAddress(text)
	if err != nil || addr.Name != "" || addr.Address != text {
		return "", ErrEmail
	}
	return text, nil
}

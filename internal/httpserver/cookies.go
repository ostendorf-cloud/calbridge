// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"net/http"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/calendar"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
)

// The cookies of the sign-in. Both carry the __Host- prefix, so a browser takes them only from
// a secure origin, for the whole host, without a Domain.
const (
	// SessionCookie holds the token of the session.
	SessionCookie = "__Host-calbridge_session"
	// AttemptCookie binds a sign-in to the browser that started it.
	AttemptCookie = "__Host-calbridge_signin"
	// ConnectCookie binds the connect of a calendar account to the browser that started it.
	ConnectCookie = "__Host-calbridge_connect"
)

// newCookie is the one place that sets the flags of a cookie. A maxAge below zero clears it.
func newCookie(name, value string, maxAge time.Duration) *http.Cookie {
	age := int(maxAge.Seconds())
	if maxAge < 0 {
		age = -1
	}
	return &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   age,
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}
}

func sessionCookie(token string) *http.Cookie {
	return newCookie(SessionCookie, token, signin.SessionLifetime)
}

func attemptCookie(token string) *http.Cookie {
	return newCookie(AttemptCookie, token, signin.AttemptLifetime)
}

func connectCookie(token string) *http.Cookie {
	return newCookie(ConnectCookie, token, calendar.ConnectAttemptLifetime)
}

func clearedCookie(name string) *http.Cookie { return newCookie(name, "", -1) }

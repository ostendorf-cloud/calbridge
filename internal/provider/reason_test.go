// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package provider_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"testing"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
)

func TestReason(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want string
	}{
		{name: "nil error", err: nil, want: provider.ReasonUnclassified},
		{name: "refused credential", err: provider.ErrCredentialRejected, want: provider.ReasonCredentialRefused},
		{name: "missing credential", err: provider.ErrCredentialMissing, want: provider.ReasonCredentialMissing},
		{name: "credential of another provider", err: provider.ErrCredentialMismatch, want: provider.ReasonCredentialOther},
		{name: "unsupported operation", err: provider.ErrUnsupported, want: provider.ReasonUnsupported},
		{name: "unknown provider", err: provider.ErrUnknownProvider, want: provider.ReasonUnknownProvider},
		{name: "unknown calendar", err: provider.ErrUnknownCalendar, want: provider.ReasonUnknownCalendar},
		{name: "unknown event", err: provider.ErrUnknownEvent, want: provider.ReasonUnknownEvent},
		{name: "stale sync token", err: provider.ErrSyncTokenInvalid, want: provider.ReasonSyncTokenInvalid},
		{name: "invalid event", err: provider.ErrInvalidEvent, want: provider.ReasonInvalidEvent},
		{name: "invalid change", err: provider.ErrInvalidChange, want: provider.ReasonInvalidChange},
		{name: "deadline", err: context.DeadlineExceeded, want: provider.ReasonTimeout},
		{name: "cancellation", err: context.Canceled, want: provider.ReasonCanceled},
		{
			name: "transport failure",
			err:  &url.Error{Op: "Get", URL: "https://caldav.example.com/", Err: errors.New("connection refused")},
			want: provider.ReasonNetwork,
		},
		{
			name: "wrapped sentinel",
			err:  fmt.Errorf("list calendars: %w", fmt.Errorf("caldav: %w", provider.ErrCredentialRejected)),
			want: provider.ReasonCredentialRefused,
		},
		{name: "joined errors", err: errors.Join(errors.New("first"), provider.ErrUnknownEvent), want: provider.ReasonUnknownEvent},
		{name: "text no sentinel names", err: errors.New("the credential was refused"), want: provider.ReasonUnclassified},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := provider.Reason(tt.err); got != tt.want {
				t.Errorf("Reason() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestClassOf(t *testing.T) {
	t.Parallel()

	tests := []struct {
		reason string
		want   string
	}{
		{provider.ReasonCredentialRefused, provider.ClassCredential},
		{provider.ReasonCredentialMissing, provider.ClassCredential},
		{provider.ReasonCredentialOther, provider.ClassCredential},
		{provider.ReasonNetwork, provider.ClassNetwork},
		{provider.ReasonTimeout, provider.ClassNetwork},
		{provider.ReasonUnknownCalendar, provider.ClassData},
		{provider.ReasonUnknownEvent, provider.ClassData},
		{provider.ReasonSyncTokenInvalid, provider.ClassData},
		{provider.ReasonInvalidEvent, provider.ClassData},
		{provider.ReasonInvalidChange, provider.ClassData},
		{provider.ReasonUnsupported, provider.ClassConfig},
		{provider.ReasonUnknownProvider, provider.ClassConfig},
		{provider.ReasonUnclassified, provider.ClassOther},
		{provider.ReasonCanceled, provider.ClassOther},
		{"grant_missing", provider.ClassOther},
	}

	for _, tt := range tests {
		t.Run(tt.reason, func(t *testing.T) {
			t.Parallel()

			if got := provider.ClassOf(tt.reason); got != tt.want {
				t.Errorf("ClassOf(%q) = %q, want %q", tt.reason, got, tt.want)
			}
		})
	}
}

func TestClass(t *testing.T) {
	t.Parallel()

	wrapped := fmt.Errorf("list calendars: %w", provider.ErrCredentialRejected)
	if got := provider.Class(wrapped); got != provider.ClassCredential {
		t.Errorf("Class(wrapped refusal) = %q, want %q", got, provider.ClassCredential)
	}

	if got := provider.Class(errors.New("the credential was refused")); got != provider.ClassOther {
		t.Errorf("Class(text only) = %q, want %q", got, provider.ClassOther)
	}
}

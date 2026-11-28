// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package storage_test

import (
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/storage"
)

func TestAPIToken_Usable(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.November, 28, 12, 0, 0, 0, time.UTC)
	earlier := now.Add(-time.Minute)

	tests := []struct {
		name  string
		token storage.APIToken
		want  bool
	}{
		{"before its expiry", storage.APIToken{ExpiresAt: now.Add(time.Hour)}, true},
		{"at its expiry", storage.APIToken{ExpiresAt: now}, false},
		{"after its expiry", storage.APIToken{ExpiresAt: earlier}, false},
		{"revoked before its expiry", storage.APIToken{ExpiresAt: now.Add(time.Hour), RevokedAt: &earlier}, false},
		{"zero value", storage.APIToken{}, false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			if got := test.token.Usable(now); got != test.want {
				t.Fatalf("Usable() = %v, want %v", got, test.want)
			}
		})
	}
}

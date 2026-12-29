// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"testing"
)

func TestAccountLimits(t *testing.T) {
	t.Parallel()
	first := context.WithValue(t.Context(), clientKey{}, "192.0.2.1")
	second := context.WithValue(t.Context(), clientKey{}, "192.0.2.2")
	allow := AccountLimits(1)
	for key, budget := range map[string]int{"passkey": 1, "email_sign_in": 1, "oidc": 3} {
		for range budget {
			if !allow(first, key) {
				t.Fatalf("%s blocked too early", key)
			}
		}
		if allow(first, key) || !allow(second, key) {
			t.Errorf("%s counters not isolated", key)
		}
	}
	if !allow(first, "one@example.org") || allow(second, "one@example.org") {
		t.Error("mail limit not shared")
	}
}

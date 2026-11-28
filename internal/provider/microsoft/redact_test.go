// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"fmt"
	"strings"
	"testing"
)

// The values below are unexported, so this test sits inside the package.
func TestUnexportedTokenHoldersCarryNoTokenIntoAMessage(t *testing.T) {
	t.Parallel()

	const access, refresh = "test-access-token-not-a-secret", "test-refresh-token-not-a-secret"

	values := map[string]any{
		"access token":   accessToken{value: access, refresh: refresh, held: refresh},
		"token response": tokenResponse{AccessToken: access, RefreshToken: refresh},
	}

	for name, v := range values {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
			if out := fmt.Sprintf(verb, v); strings.Contains(out, access) || strings.Contains(out, refresh) {
				t.Errorf("%s through %s carries a token: %s", name, verb, out)
			}
		}
	}
}

// SPDX-License-Identifier: Elastic-2.0

package connector_test

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

func TestWindowAt(t *testing.T) {
	t.Parallel()

	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatalf("load Europe/Berlin: %v", err)
	}
	utc := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }
	tests := []struct {
		name      string
		now       time.Time
		wantStart time.Time
		wantEnd   time.Time
	}{
		{"midnight", utc(2026, 12, 20), utc(2026, 11, 20), utc(2027, 12, 20)},
		{"last second of the day", time.Date(2026, 12, 20, 23, 59, 59, 0, time.UTC), utc(2026, 11, 20), utc(2027, 12, 20)},
		{"one second before midnight", time.Date(2026, 12, 19, 23, 59, 59, 0, time.UTC), utc(2026, 11, 19), utc(2027, 12, 19)},
		{"local time of another zone", time.Date(2026, 12, 20, 0, 30, 0, 0, berlin), utc(2026, 11, 19), utc(2027, 12, 19)},
		{"across a time change", time.Date(2026, 3, 29, 1, 30, 0, 0, time.UTC), utc(2026, 2, 27), utc(2027, 3, 29)},
		{"leap day", utc(2028, 2, 29), utc(2028, 1, 30), utc(2029, 2, 28)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := connector.WindowAt(tt.now)
			if !got.Start.Equal(tt.wantStart) || !got.End.Equal(tt.wantEnd) {
				t.Errorf("WindowAt = %v to %v, want %v to %v", got.Start, got.End, tt.wantStart, tt.wantEnd)
			}
			if got.Start.Location() != time.UTC || got.End.Location() != time.UTC {
				t.Error("window is not in UTC")
			}
		})
	}
}

func TestChallengeRFC7636(t *testing.T) {
	t.Parallel()

	// RFC 7636 appendix B.
	got := connector.Challenge("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk")
	if want := "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"; got != want {
		t.Errorf("Challenge = %q, want %q", got, want)
	}
}

func TestNewVerifier(t *testing.T) {
	t.Parallel()

	a, b := connector.NewVerifier(), connector.NewVerifier()
	if a == b {
		t.Error("two verifiers are equal")
	}
	if len(a) != 43 || strings.ContainsAny(a, "=+/") {
		t.Errorf("verifier %q is not 32 bytes of base64url without padding", a)
	}
}

func TestCodeOf(t *testing.T) {
	t.Parallel()

	err := fmt.Errorf("wrapped: %w", &connector.Error{Code: connector.CodeThrottled, RetryAfter: time.Second})
	if got := connector.CodeOf(err); got != connector.CodeThrottled {
		t.Errorf("CodeOf = %q", got)
	}
	if got := connector.CodeOf(errors.New("other")); got != "" {
		t.Errorf("CodeOf(other) = %q", got)
	}
}

func TestCredentialNeverLogs(t *testing.T) {
	t.Parallel()

	cred := connector.Credential{
		AccessToken:  config.Secret("access-token-value"),
		RefreshToken: config.Secret("refresh-token-value"),
		Expiry:       time.Unix(0, 0).UTC(),
	}
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	logger.Info("credential", "credential", cred, "value", fmt.Sprintf("%v %+v %#v", cred, cred, cred))
	if out := buf.String(); strings.Contains(out, "token-value") {
		t.Errorf("log line holds a token: %s", out)
	}
}

// SPDX-License-Identifier: Elastic-2.0

package invitation_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/calbridge/internal/invitation"
)

func TestNewTokenRoundTrip(t *testing.T) {
	t.Parallel()

	raw := bytes.Repeat([]byte{0xab}, invitation.TokenBytes)
	token, hash, err := invitation.NewToken(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("NewToken: %v", err)
	}
	if want := base64.RawURLEncoding.EncodeToString(raw); token != want {
		t.Errorf("token = %q, want %q", token, want)
	}
	if len(token) != 43 {
		t.Errorf("len(token) = %d, want 43", len(token))
	}
	sum := sha256.Sum256(raw)
	if !bytes.Equal(hash, sum[:]) {
		t.Error("the hash is not the SHA-256 of the 32 bytes")
	}
	parsed, err := invitation.ParseToken(token)
	if err != nil {
		t.Fatalf("ParseToken: %v", err)
	}
	if !bytes.Equal(parsed, hash) {
		t.Error("ParseToken does not return the hash NewToken returned")
	}
}

func TestNewTokenFailsOnShortRandom(t *testing.T) {
	t.Parallel()

	if _, _, err := invitation.NewToken(bytes.NewReader([]byte{1, 2, 3})); err == nil {
		t.Fatal("NewToken accepted a source with too few bytes")
	}
}

func TestNewTokenIsRandom(t *testing.T) {
	t.Parallel()

	seen := map[string]bool{}
	for range 50 {
		token, _, err := invitation.NewToken(invitation.RandomSource())
		if err != nil {
			t.Fatal(err)
		}
		if seen[token] {
			t.Fatalf("token %q came twice", token)
		}
		seen[token] = true
	}
}

func TestParseToken(t *testing.T) {
	t.Parallel()

	valid := strings.Repeat("A", 43)
	// The last character of 43 base64url characters carries 4 bits and 2 spare bits. A
	// character with a spare bit set decodes to the same bytes, so it is refused.
	nonCanonical := strings.Repeat("A", 42) + "B"
	tests := []struct {
		name string
		text string
		ok   bool
	}{
		{"valid", valid, true},
		{"empty", "", false},
		{"short", strings.Repeat("A", 42), false},
		{"long", strings.Repeat("A", 44), false},
		{"padded", strings.Repeat("A", 43) + "=", false},
		{"standard alphabet plus", strings.Repeat("A", 42) + "+", false},
		{"standard alphabet slash", strings.Repeat("A", 42) + "/", false},
		{"space", strings.Repeat("A", 42) + " ", false},
		{"newline", strings.Repeat("A", 42) + "\n", false},
		{"unicode", strings.Repeat("A", 42) + "é", false},
		{"null byte", strings.Repeat("A", 42) + "\x00", false},
		{"non canonical", nonCanonical, false},
		{"dash and underscore", strings.Repeat("-_", 21) + "A", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			hash, err := invitation.ParseToken(tt.text)
			if tt.ok {
				if err != nil || len(hash) != sha256.Size {
					t.Fatalf("ParseToken = %x, %v, want a hash", hash, err)
				}
				return
			}
			if !errors.Is(err, invitation.ErrToken) || hash != nil {
				t.Fatalf("ParseToken = %x, %v, want ErrToken", hash, err)
			}
		})
	}
}

func TestLink(t *testing.T) {
	t.Parallel()

	tests := []struct{ app, want string }{
		{"https://app.calbridge.de", "https://app.calbridge.de/invite#TOKEN"},
		{"https://app.calbridge.de/", "https://app.calbridge.de/invite#TOKEN"},
		{"http://localhost:3000", "http://localhost:3000/invite#TOKEN"},
	}
	for _, tt := range tests {
		if got := invitation.Link(tt.app, "TOKEN"); got != tt.want {
			t.Errorf("Link(%q) = %q, want %q", tt.app, got, tt.want)
		}
	}
}

func FuzzParseToken(f *testing.F) {
	for _, seed := range []string{
		"", strings.Repeat("A", 43), strings.Repeat("A", 42) + "B", strings.Repeat("_", 43),
		strings.Repeat("A", 44), "é", "\x00", strings.Repeat("A", 42) + "=", "AAAA AAAA",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		hash, err := invitation.ParseToken(text)
		if err != nil {
			if hash != nil {
				t.Fatalf("an error came with a hash: %x", hash)
			}
			return
		}
		// What ParseToken accepts is exactly the canonical text of 32 bytes.
		raw, decodeErr := base64.RawURLEncoding.DecodeString(text)
		if decodeErr != nil || len(raw) != invitation.TokenBytes {
			t.Fatalf("accepted %q, which is not 32 bytes of base64url", text)
		}
		if base64.RawURLEncoding.EncodeToString(raw) != text {
			t.Fatalf("accepted %q, which is not canonical", text)
		}
		sum := sha256.Sum256(raw)
		if !bytes.Equal(hash, sum[:]) {
			t.Fatalf("wrong hash for %q", text)
		}
	})
}

// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package apitoken_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/calbridge/internal/apitoken"
)

func TestGenerate(t *testing.T) {
	t.Parallel()

	secret, hash, err := apitoken.Generate()
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}

	if !strings.HasPrefix(secret, apitoken.Prefix) {
		t.Fatalf("secret does not start with %q", apitoken.Prefix)
	}

	if len(hash) != 32 {
		t.Fatalf("hash length = %d, want 32", len(hash))
	}

	parsed, ok := apitoken.Parse(secret)
	if !ok {
		t.Fatal("Parse() refused a secret Generate() made")
	}

	if !bytes.Equal(parsed, hash) {
		t.Fatal("Parse() and Generate() disagree on the hash")
	}

	other, otherHash, err := apitoken.Generate()
	if err != nil {
		t.Fatalf("second Generate() error = %v", err)
	}

	if other == secret || bytes.Equal(otherHash, hash) {
		t.Fatal("two secrets are equal")
	}

	if bytes.Contains(hash, []byte(secret)) {
		t.Fatal("the hash contains the secret")
	}
}

func TestParse(t *testing.T) {
	t.Parallel()

	secret, _, err := apitoken.Generate()
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}

	tests := []struct {
		name  string
		value string
		want  bool
	}{
		{"a minted secret", secret, true},
		{"empty", "", false},
		{"prefix only", apitoken.Prefix, false},
		{"missing prefix", secret[len(apitoken.Prefix):], false},
		{"a wrong prefix", "xyz_" + secret[len(apitoken.Prefix):], false},
		{"too short", secret[:len(secret)-1], false},
		{"too long", secret + "A", false},
		{"not base64url", apitoken.Prefix + strings.Repeat("!", len(secret)-len(apitoken.Prefix)), false},
		{"with a space", secret[:10] + " " + secret[11:], false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			hash, ok := apitoken.Parse(test.value)
			if ok != test.want {
				t.Fatalf("Parse() ok = %v, want %v", ok, test.want)
			}

			if ok != (hash != nil) {
				t.Fatalf("Parse() hash = %v with ok = %v", hash, ok)
			}
		})
	}
}

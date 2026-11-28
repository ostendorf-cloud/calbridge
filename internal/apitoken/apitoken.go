// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

// Package apitoken mints and recognises the bearer secrets an MCP client
// sends. A secret is "cbt_" followed by 256 random bits in base64url. Only
// its SHA-256 hash is ever stored, so the database cannot give a secret
// back. The hash is enough to look a token up because the secret is random
// and long, not a password a person chose.
package apitoken

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
)

// Prefix starts every secret. It lets a person and a secret scanner
// recognise one.
const Prefix = "cbt_"

// secretBytes is the random part of a secret, in bytes.
const secretBytes = 32

// secretLength is the length of a well formed secret.
var secretLength = len(Prefix) + base64.RawURLEncoding.EncodedLen(secretBytes)

// Generate returns a new secret and its hash. The caller shows the secret
// once and stores the hash.
func Generate() (secret string, hash []byte, err error) {
	raw := make([]byte, secretBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, fmt.Errorf("apitoken: read random bytes: %w", err)
	}

	secret = Prefix + base64.RawURLEncoding.EncodeToString(raw)

	return secret, Hash(secret), nil
}

// Hash returns the SHA-256 hash of a secret.
func Hash(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))

	return sum[:]
}

// Parse reports whether value is shaped like a secret and returns its
// hash if so. A value of any other shape cannot be a secret, so the caller
// refuses it without a lookup. The check reads nothing the database holds,
// so it says nothing about whether a token exists.
func Parse(value string) ([]byte, bool) {
	if len(value) != secretLength || !strings.HasPrefix(value, Prefix) {
		return nil, false
	}

	if _, err := base64.RawURLEncoding.DecodeString(value[len(Prefix):]); err != nil {
		return nil, false
	}

	return Hash(value), true
}

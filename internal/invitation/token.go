// SPDX-License-Identifier: Elastic-2.0

package invitation

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	// TokenBytes is the number of random bytes in a token.
	TokenBytes = 32
	// tokenLength is the length of a token as text: 32 bytes in base64url without padding.
	tokenLength = 43
)

// ErrToken is the error of a text that is not a token.
var ErrToken = errors.New("invitation: not a token")

// NewToken returns a new random token as text, and its hash. Only the hash is stored.
func NewToken(random io.Reader) (token string, hash []byte, err error) {
	raw := make([]byte, TokenBytes)
	if _, err := io.ReadFull(random, raw); err != nil {
		return "", nil, fmt.Errorf("read random bytes: %w", err)
	}
	sum := sha256.Sum256(raw)
	return base64.RawURLEncoding.EncodeToString(raw), sum[:], nil
}

// RandomSource is the source of the random bytes of a token.
func RandomSource() io.Reader { return rand.Reader }

// ParseToken checks that text is a token and returns its hash. A token is exactly 32 bytes in
// base64url without padding, so it has 43 characters of the alphabet A-Z, a-z, 0-9, - and _.
// The text has to be the canonical form: a text that decodes to the same bytes in another
// spelling is refused.
func ParseToken(text string) ([]byte, error) {
	if len(text) != tokenLength {
		return nil, ErrToken
	}
	for _, c := range text {
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return nil, ErrToken
		}
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(text)
	if err != nil || len(raw) != TokenBytes {
		return nil, ErrToken
	}
	sum := sha256.Sum256(raw)
	return sum[:], nil
}

// Link returns the address an invitation is handed over as: the address of the app, the path
// /invite and the token as the fragment. A fragment never reaches a server, so no log holds it.
func Link(appURL, token string) string {
	return strings.TrimRight(appURL, "/") + "/invite#" + token
}

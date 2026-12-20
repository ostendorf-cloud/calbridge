// SPDX-License-Identifier: Elastic-2.0

// Package secretbox encrypts the secrets calbridge stores: the credentials of a provider
// account and the sync tokens of a calendar. The name is the name of the idea. The algorithm
// is AES-256-GCM with associated data, as decision 0001 requires: a ciphertext is bound to the
// organization, the row and the purpose it was made for, and it does not open anywhere else.
//
// A Keyring holds several keys by ID. New data is sealed with the current key, and old data
// opens as long as its key is in the ring, so keys rotate without a stop.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

// KeySize is the size of a key in bytes.
const KeySize = 32

// ErrUnknownKey means the key ID of a ciphertext is not in the ring.
var ErrUnknownKey = errors.New("secretbox: the key ID is not in the keyring")

// ErrOpen means a ciphertext did not open: the key, the nonce, the associated data or the
// ciphertext itself is not the one it was made with. It says no more on purpose.
var ErrOpen = errors.New("secretbox: cannot open the ciphertext")

// Purpose says what a ciphertext is for. It is part of the associated data.
type Purpose string

// The purposes.
const (
	PurposeCredential Purpose = "credential"
	PurposeSyncToken  Purpose = "sync_token"
)

// AAD returns the associated data of a row: the organization, the row and the purpose.
func AAD(organization, row uuid.UUID, purpose Purpose) []byte {
	return []byte("calbridge/v1|" + organization.String() + "|" + row.String() + "|" + string(purpose))
}

var keyID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// Keyring holds keys by ID. Its methods are safe for concurrent use.
type Keyring struct {
	current string
	aeads   map[string]cipher.AEAD
}

// New returns a keyring that seals with the key named currentID. Every key has KeySize bytes
// and an ID of lower case letters, digits and hyphens, at most 32 characters. The errors name
// the ID and never a key.
func New(currentID string, keys map[string][]byte) (*Keyring, error) {
	ring := &Keyring{current: currentID, aeads: make(map[string]cipher.AEAD, len(keys))}
	for id, key := range keys {
		if !keyID.MatchString(id) {
			return nil, errors.New("secretbox: a key ID must be 1 to 32 characters of a-z, 0-9 and -, and start with a letter or digit")
		}
		if len(key) != KeySize {
			return nil, fmt.Errorf("secretbox: the key %q is not %d bytes", id, KeySize)
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, fmt.Errorf("secretbox: the key %q is not usable", id)
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, fmt.Errorf("secretbox: the key %q is not usable", id)
		}
		ring.aeads[id] = aead
	}
	if _, ok := ring.aeads[currentID]; !ok {
		return nil, fmt.Errorf("secretbox: the current key ID %q is not among the keys", currentID)
	}
	return ring, nil
}

// Current returns the ID of the key that seals.
func (k *Keyring) Current() string { return k.current }

// Seal encrypts plaintext with the current key and a fresh random nonce. aad is bound to the
// ciphertext and has to be the same for Open.
func (k *Keyring) Seal(plaintext, aad []byte) (ciphertext, nonce []byte, id string) {
	aead := k.aeads[k.current]
	nonce = make([]byte, aead.NonceSize())
	// Since Go 1.24 rand.Read never returns an error: it ends the program on failure.
	_, _ = rand.Read(nonce)
	return aead.Seal(nil, nonce, plaintext, aad), nonce, k.current
}

// Open decrypts a ciphertext made by Seal with the key named keyID.
func (k *Keyring) Open(ciphertext, nonce []byte, keyID string, aad []byte) ([]byte, error) {
	aead, ok := k.aeads[keyID]
	if !ok {
		return nil, ErrUnknownKey
	}
	if len(nonce) != aead.NonceSize() {
		return nil, ErrOpen
	}
	plaintext, err := aead.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return nil, ErrOpen
	}
	return plaintext, nil
}

// ParseKeys reads the setting CALBRIDGE_ENCRYPTION_KEYS: pairs of an ID and a standard base64
// key, `id:key`, separated by commas. An empty text gives no keys. An error names the number
// of the entry and what is wrong, never the text of the entry.
func ParseKeys(text string) (map[string][]byte, error) {
	keys := map[string][]byte{}
	if strings.TrimSpace(text) == "" {
		return keys, nil
	}
	for i, entry := range strings.Split(text, ",") {
		n := i + 1
		entry = strings.TrimSpace(entry)
		id, encoded, found := strings.Cut(entry, ":")
		switch {
		case entry == "":
			return nil, fmt.Errorf("entry %d is empty", n)
		case !found:
			return nil, fmt.Errorf("entry %d is not id:key", n)
		case !keyID.MatchString(id):
			return nil, fmt.Errorf("entry %d: the ID must be 1 to 32 characters of a-z, 0-9 and -, and start with a letter or digit", n)
		}
		if _, dup := keys[id]; dup {
			return nil, fmt.Errorf("entry %d: the ID %q is used twice", n, id)
		}
		key, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return nil, fmt.Errorf("entry %d: the key is not standard base64", n)
		}
		if len(key) != KeySize {
			return nil, fmt.Errorf("entry %d: the key must be %d bytes, 44 base64 characters", n, KeySize)
		}
		keys[id] = key
	}
	return keys, nil
}

// SPDX-License-Identifier: Elastic-2.0

package secretbox_test

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/secretbox"
)

func key(b byte) []byte { return bytes.Repeat([]byte{b}, secretbox.KeySize) }

func ring(t *testing.T, current string, keys map[string][]byte) *secretbox.Keyring {
	t.Helper()
	r, err := secretbox.New(current, keys)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return r
}

var (
	org  = uuid.MustParse("0192f000-0000-7000-8000-000000000001")
	row  = uuid.MustParse("0192f000-0000-7000-8000-000000000002")
	aad  = secretbox.AAD(org, row, secretbox.PurposeCredential)
	text = []byte(`{"access_token":"ya29.secret","refresh_token":"1//secret"}`)
)

func TestAAD(t *testing.T) {
	t.Parallel()

	want := "calbridge/v1|" + org.String() + "|" + row.String() + "|credential"
	if got := string(secretbox.AAD(org, row, secretbox.PurposeCredential)); got != want {
		t.Errorf("AAD = %q, want %q", got, want)
	}
}

func TestRoundTrip(t *testing.T) {
	t.Parallel()

	r := ring(t, "a", map[string][]byte{"a": key(1)})
	ciphertext, nonce, id := r.Seal(text, aad)
	if id != "a" || len(nonce) != 12 {
		t.Fatalf("Seal gave key %q and a nonce of %d bytes", id, len(nonce))
	}
	if bytes.Contains(ciphertext, []byte("ya29")) {
		t.Error("the ciphertext holds the plaintext")
	}
	got, err := r.Open(ciphertext, nonce, id, aad)
	if err != nil || !bytes.Equal(got, text) {
		t.Errorf("Open = %q, %v", got, err)
	}
}

func TestOpenFails(t *testing.T) {
	t.Parallel()

	r := ring(t, "a", map[string][]byte{"a": key(1), "b": key(2)})
	ciphertext, nonce, id := r.Seal(text, aad)
	otherOrg := uuid.MustParse("0192f000-0000-7000-8000-000000000003")
	flipped := bytes.Clone(ciphertext)
	flipped[0] ^= 1
	otherNonce := bytes.Clone(nonce)
	otherNonce[0] ^= 1

	tests := []struct {
		name       string
		ciphertext []byte
		nonce      []byte
		key        string
		aad        []byte
		want       error
	}{
		{"other organization", ciphertext, nonce, id, secretbox.AAD(otherOrg, row, secretbox.PurposeCredential), secretbox.ErrOpen},
		{"other row", ciphertext, nonce, id, secretbox.AAD(org, otherOrg, secretbox.PurposeCredential), secretbox.ErrOpen},
		{"other purpose", ciphertext, nonce, id, secretbox.AAD(org, row, secretbox.PurposeSyncToken), secretbox.ErrOpen},
		{"no associated data", ciphertext, nonce, id, nil, secretbox.ErrOpen},
		{"other key", ciphertext, nonce, "b", aad, secretbox.ErrOpen},
		{"unknown key ID", ciphertext, nonce, "c", aad, secretbox.ErrUnknownKey},
		{"changed ciphertext", flipped, nonce, id, aad, secretbox.ErrOpen},
		{"other nonce", ciphertext, otherNonce, id, aad, secretbox.ErrOpen},
		{"short nonce", ciphertext, nonce[:4], id, aad, secretbox.ErrOpen},
		{"no nonce", ciphertext, nil, id, aad, secretbox.ErrOpen},
		{"no ciphertext", nil, nonce, id, aad, secretbox.ErrOpen},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := r.Open(tt.ciphertext, tt.nonce, tt.key, tt.aad)
			if !errors.Is(err, tt.want) {
				t.Errorf("error = %v, want %v", err, tt.want)
			}
			if got != nil {
				t.Errorf("Open returned %q with an error", got)
			}
		})
	}
}

func TestSealIsFresh(t *testing.T) {
	t.Parallel()

	r := ring(t, "a", map[string][]byte{"a": key(1)})
	c1, n1, _ := r.Seal(text, aad)
	c2, n2, _ := r.Seal(text, aad)
	if bytes.Equal(n1, n2) {
		t.Error("two seals share a nonce")
	}
	if bytes.Equal(c1, c2) {
		t.Error("two seals of one plaintext share a ciphertext")
	}
}

func TestRotation(t *testing.T) {
	t.Parallel()

	old := ring(t, "a", map[string][]byte{"a": key(1)})
	ciphertext, nonce, id := old.Seal(text, aad)

	rotated := ring(t, "b", map[string][]byte{"a": key(1), "b": key(2)})
	got, err := rotated.Open(ciphertext, nonce, id, aad)
	if err != nil || !bytes.Equal(got, text) {
		t.Errorf("the old key does not open the old data: %q, %v", got, err)
	}
	if _, _, newID := rotated.Seal(text, aad); newID != "b" || rotated.Current() != "b" {
		t.Errorf("Seal uses key %q, want b", newID)
	}

	dropped := ring(t, "b", map[string][]byte{"b": key(2)})
	if _, err := dropped.Open(ciphertext, nonce, id, aad); !errors.Is(err, secretbox.ErrUnknownKey) {
		t.Errorf("a removed key still opens: %v", err)
	}
}

func TestNew(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		current string
		keys    map[string][]byte
		ok      bool
	}{
		{"one key", "a", map[string][]byte{"a": key(1)}, true},
		{"id with digits and hyphens", "k-2026", map[string][]byte{"k-2026": key(1)}, true},
		{"id of 32 characters", strings.Repeat("a", 32), map[string][]byte{strings.Repeat("a", 32): key(1)}, true},
		{"no keys", "a", nil, false},
		{"current not among the keys", "b", map[string][]byte{"a": key(1)}, false},
		{"short key", "a", map[string][]byte{"a": key(1)[:16]}, false},
		{"long key", "a", map[string][]byte{"a": append(key(1), 1)}, false},
		{"upper case id", "A", map[string][]byte{"A": key(1)}, false},
		{"id with a colon", "a:b", map[string][]byte{"a:b": key(1)}, false},
		{"id of 33 characters", strings.Repeat("a", 33), map[string][]byte{strings.Repeat("a", 33): key(1)}, false},
		{"id that starts with a hyphen", "-a", map[string][]byte{"-a": key(1)}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := secretbox.New(tt.current, tt.keys)
			if (err == nil) != tt.ok {
				t.Errorf("error = %v, want ok = %t", err, tt.ok)
			}
		})
	}
}

func TestNewErrorHasNoKey(t *testing.T) {
	t.Parallel()

	k := key(7)
	_, err := secretbox.New("a", map[string][]byte{"a": k[:16]})
	if err == nil {
		t.Fatal("a short key was accepted")
	}
	for _, leak := range []string{base64.StdEncoding.EncodeToString(k[:16]), string(k[:16])} {
		if strings.Contains(err.Error(), leak) {
			t.Errorf("the error holds key material: %v", err)
		}
	}
}

func TestParseKeys(t *testing.T) {
	t.Parallel()

	good1 := base64.StdEncoding.EncodeToString(key(1))
	good2 := base64.StdEncoding.EncodeToString(key(2))
	tests := []struct {
		name string
		text string
		want []string
		bad  string
	}{
		{name: "empty", text: "", want: nil},
		{name: "blank", text: "  \n", want: nil},
		{name: "one", text: "a:" + good1, want: []string{"a"}},
		{name: "two with spaces", text: " a:" + good1 + " , b:" + good2 + " ", want: []string{"a", "b"}},
		{name: "short key", text: "a:" + base64.StdEncoding.EncodeToString(key(1)[:16]), bad: "entry 1: the key must be 32 bytes"},
		{name: "bad base64", text: "a:" + good1 + ",b:not base64!", bad: "entry 2: the key is not standard base64"},
		{name: "url alphabet", text: "a:" + strings.NewReplacer("+", "-", "/", "_").Replace(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0xfb}, 32))), bad: "entry 1"},
		{name: "duplicate ID", text: "a:" + good1 + ",a:" + good2, bad: `entry 2: the ID "a" is used twice`},
		{name: "upper case ID", text: "A:" + good1, bad: "entry 1: the ID must be"},
		{name: "empty ID", text: ":" + good1, bad: "entry 1: the ID must be"},
		{name: "no colon", text: good1, bad: "entry 1 is not id:key"},
		{name: "empty entry", text: "a:" + good1 + ",", bad: "entry 2 is empty"},
		{name: "empty key", text: "a:", bad: "entry 1: the key must be"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := secretbox.ParseKeys(tt.text)
			if tt.bad != "" {
				if err == nil || !strings.Contains(err.Error(), tt.bad) {
					t.Fatalf("error = %v, want %q", err, tt.bad)
				}
				if strings.Contains(err.Error(), good1) || strings.Contains(err.Error(), good2) {
					t.Errorf("the error holds a key: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseKeys: %v", err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("keys = %d, want %v", len(got), tt.want)
			}
			for _, id := range tt.want {
				if len(got[id]) != secretbox.KeySize {
					t.Errorf("key %q has %d bytes", id, len(got[id]))
				}
			}
		})
	}
}

func FuzzParseKeys(f *testing.F) {
	good := base64.StdEncoding.EncodeToString(key(1))
	for _, seed := range []string{
		"", "a:" + good, "a:" + good + ",b:" + good, ":", ",", "a:", "a", "a:" + good + ",a:" + good,
		"A:" + good, "a:!!!", strings.Repeat("a", 40) + ":" + good, "a:" + good + ",", "\x00:\x00",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		keys, err := secretbox.ParseKeys(text)
		if err != nil {
			// An error never repeats the key part of an entry.
			for entry := range strings.SplitSeq(text, ",") {
				if _, secret, ok := strings.Cut(strings.TrimSpace(entry), ":"); ok && len(secret) >= 8 && strings.Contains(err.Error(), secret) {
					t.Fatalf("the error %q holds the key part %q", err, secret)
				}
			}
			return
		}
		for id, k := range keys {
			if len(k) != secretbox.KeySize {
				t.Fatalf("key %q has %d bytes", id, len(k))
			}
		}
		// What parses is usable, as far as the current ID goes.
		for id := range keys {
			if _, err := secretbox.New(id, keys); err != nil {
				t.Fatalf("New rejects a parsed ring: %v", err)
			}
			break
		}
	})
}

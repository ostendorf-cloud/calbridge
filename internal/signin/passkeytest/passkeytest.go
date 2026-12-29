// SPDX-License-Identifier: Elastic-2.0

// Package passkeytest is a software authenticator for tests. It makes the JSON that
// PublicKeyCredential.toJSON() returns for a registration and for a sign-in: an ES256 key, the
// attestation "none", and assertions with a sign count and a user handle the test chooses.
package passkeytest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"testing"

	"github.com/fxamacker/cbor/v2"
)

// Flags of the authenticator data.
const (
	flagUserPresent  = 0x01
	flagUserVerified = 0x04
	flagBackupElig   = 0x08
	flagBackupState  = 0x10
	flagAttested     = 0x40
)

var b64 = base64.RawURLEncoding

// Authenticator is one credential in a software authenticator.
type Authenticator struct {
	t   testing.TB
	Key *ecdsa.PrivateKey
	// CredentialID is made at New. A test may replace it.
	CredentialID []byte
	// Origin is the origin the client reports. The default is https://app.example.org.
	Origin string
	// RPID overrides the relying party ID the authenticator hashes. Empty means the one of the
	// options.
	RPID string
	// SkipUserVerification leaves the UV flag out.
	SkipUserVerification bool
	// BackupEligible and BackupState set the flags BE and BS.
	BackupEligible, BackupState bool
	// BadSignature breaks the signature of the next answers.
	BadSignature bool
}

// New makes an authenticator with a new key and a new credential ID.
func New(t testing.TB) *Authenticator {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	id := make([]byte, 32)
	if _, err := rand.Read(id); err != nil {
		t.Fatalf("random: %v", err)
	}
	return &Authenticator{t: t, Key: key, CredentialID: id, Origin: "https://app.example.org"}
}

// ID is the credential ID in base64url without padding, as the subject of the identity.
func (a *Authenticator) ID() string { return b64.EncodeToString(a.CredentialID) }

type options struct {
	PublicKey struct {
		Challenge string `json:"challenge"`
		RP        struct {
			ID string `json:"id"`
		} `json:"rp"`
		RPID string `json:"rpId"`
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	} `json:"publicKey"`
}

func (a *Authenticator) parse(raw []byte) options {
	a.t.Helper()
	var o options
	if err := json.Unmarshal(raw, &o); err != nil {
		a.t.Fatalf("parse options: %v", err)
	}
	return o
}

func (a *Authenticator) flags(extra byte) byte {
	f := byte(flagUserPresent) | extra
	if !a.SkipUserVerification {
		f |= flagUserVerified
	}
	if a.BackupEligible {
		f |= flagBackupElig
	}
	if a.BackupState {
		f |= flagBackupState
	}
	return f
}

func (a *Authenticator) rpHash(fromOptions string) [32]byte {
	if a.RPID != "" {
		return sha256.Sum256([]byte(a.RPID))
	}
	return sha256.Sum256([]byte(fromOptions))
}

func (a *Authenticator) clientData(kind, challenge string) []byte {
	out, err := json.Marshal(map[string]any{"type": kind, "challenge": challenge, "origin": a.Origin, "crossOrigin": false})
	if err != nil {
		a.t.Fatal(err)
	}
	return out
}

// PublicKey returns the COSE public key persisted by the old service.
func (a *Authenticator) PublicKey() []byte {
	x, y := a.Key.X.FillBytes(make([]byte, 32)), a.Key.Y.FillBytes(make([]byte, 32))
	cose, err := cbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: x, -3: y})
	if err != nil {
		a.t.Fatal(err)
	}
	return cose
}

// Register answers the creation options with a new credential. The UserHandle of the options is
// not used, because the answer of a registration holds none.
func (a *Authenticator) Register(creationOptions []byte) []byte {
	a.t.Helper()
	o := a.parse(creationOptions)
	rp := a.rpHash(o.PublicKey.RP.ID)

	var data []byte
	data = append(data, rp[:]...)
	data = append(data, a.flags(flagAttested))
	data = binary.BigEndian.AppendUint32(data, 0)
	data = append(data, make([]byte, 16)...)                                // The AAGUID of "no model".
	data = binary.BigEndian.AppendUint16(data, uint16(len(a.CredentialID))) //nolint:gosec // G115: a test credential ID is 32 bytes.
	data = append(data, a.CredentialID...)
	data = append(data, a.PublicKey()...)
	attestation, err := cbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": data})
	if err != nil {
		a.t.Fatal(err)
	}
	return a.credentialJSON(map[string]any{
		"clientDataJSON":    b64.EncodeToString(a.clientData("webauthn.create", o.PublicKey.Challenge)),
		"attestationObject": b64.EncodeToString(attestation),
		"transports":        []string{"internal"},
	})
}

// Assert answers the request options with a signature. The sign count and the user handle are the
// ones the test wants the server to see. A nil userHandle leaves the field out.
func (a *Authenticator) Assert(requestOptions []byte, count uint32, userHandle []byte) []byte {
	a.t.Helper()
	o := a.parse(requestOptions)
	rp := a.rpHash(o.PublicKey.RPID)

	var data []byte
	data = append(data, rp[:]...)
	data = append(data, a.flags(0))
	data = binary.BigEndian.AppendUint32(data, count)
	clientData := a.clientData("webauthn.get", o.PublicKey.Challenge)
	hash := sha256.Sum256(clientData)
	signed := sha256.Sum256(append(append([]byte{}, data...), hash[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, a.Key, signed[:])
	if err != nil {
		a.t.Fatal(err)
	}
	if a.BadSignature {
		sig[len(sig)-1] ^= 0xff
	}
	response := map[string]any{
		"clientDataJSON":    b64.EncodeToString(clientData),
		"authenticatorData": b64.EncodeToString(data),
		"signature":         b64.EncodeToString(sig),
	}
	if userHandle != nil {
		response["userHandle"] = b64.EncodeToString(userHandle)
	}
	return a.credentialJSON(response)
}

func (a *Authenticator) credentialJSON(response map[string]any) []byte {
	out, err := json.Marshal(map[string]any{
		"id":                      a.ID(),
		"rawId":                   a.ID(),
		"type":                    "public-key",
		"authenticatorAttachment": "platform",
		"response":                response,
		"clientExtensionResults":  map[string]any{},
	})
	if err != nil {
		a.t.Fatal(err)
	}
	return out
}

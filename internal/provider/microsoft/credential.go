// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
)

// Credential authenticates one Microsoft account: the refresh token the
// user's consent produced. The access token is short lived and never part
// of it, so nothing that lasts longer than an hour is held anywhere but
// here, and here it is encrypted by the storage layer before it reaches
// the database.
//
// Every field is unexported and no method returns the token, so the
// secret leaves this package only inside the request body of a token
// refresh. String and LogValue are what a formatted log line and a slog
// attribute reach, and both leave it out.
type Credential struct {
	connection   string
	refreshToken string
}

// NewCredential returns a credential for one connection. It is the only
// way to build one with a refresh token in it.
func NewCredential(connection, refreshToken string) (Credential, error) {
	switch {
	case connection == "":
		return Credential{}, fmt.Errorf("microsoft credential names no connection: %w", provider.ErrCredentialMissing)
	case refreshToken == "":
		return Credential{}, fmt.Errorf("microsoft credential for connection %q carries no refresh token: %w",
			connection, provider.ErrCredentialMissing)
	}

	return Credential{connection: connection, refreshToken: refreshToken}, nil
}

// Provider returns the connector this credential authenticates against.
func (c Credential) Provider() provider.ID { return ID }

// Connection returns the stored provider connection it was loaded from.
func (c Credential) Connection() string { return c.connection }

// String renders the credential without its token, so a credential
// reaching a format directive or an error message carries no secret.
func (c Credential) String() string {
	return fmt.Sprintf("microsoft credential (connection %s)", c.connection)
}

// GoString renders the credential for the %#v verb, which would otherwise
// print every unexported field.
func (c Credential) GoString() string { return c.String() }

// LogValue renders the credential for log/slog, without its token.
func (c Credential) LogValue() slog.Value {
	return slog.GroupValue(slog.String("connection", c.connection))
}

// storedCredential is the serialised shape internal/storage holds as a
// connection's credentials. The storage layer encrypts those bytes before
// they reach the database and decrypts them on the way out, so this
// package hands over the plain form and nothing else.
type storedCredential struct {
	RefreshToken string `json:"refresh_token"`
}

// EncodeCredential serialises the credential for storage. It is named for
// the boundary it serves rather than implementing json.Marshaler, so a
// credential caught up in an unrelated json.Marshal of some larger value
// serialises to an empty object instead of to its token.
func EncodeCredential(cred Credential) ([]byte, error) {
	out, err := json.Marshal(storedCredential{RefreshToken: cred.refreshToken})
	if err != nil {
		return nil, fmt.Errorf("encode microsoft credential: %w", err)
	}

	return out, nil
}

// DecodeCredential implements provider.CredentialDecoder, which is what
// turns the bytes stored for a connection into the credential this
// connector authenticates with.
func (c *Connector) DecodeCredential(connection string, raw []byte) (provider.Credential, error) {
	cred, err := DecodeCredential(connection, raw)
	if err != nil {
		// A typed nil behind the interface would read as a credential to
		// every caller that checks for one, so the failure returns none.
		return nil, err
	}

	return cred, nil
}

// DecodeCredential reads back what EncodeCredential wrote, for one
// connection. An error names the connection and never a value in the
// bytes.
func DecodeCredential(connection string, raw []byte) (Credential, error) {
	var stored storedCredential
	if err := json.Unmarshal(raw, &stored); err != nil {
		// The error from encoding/json can quote the input, which here is
		// a decrypted credential, so only the fact of the failure is kept.
		return Credential{}, fmt.Errorf("decode microsoft credential for connection %q: %w", connection, ErrMalformedCredential)
	}

	return NewCredential(connection, stored.RefreshToken)
}

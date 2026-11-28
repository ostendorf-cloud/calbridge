// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package microsoft_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/provider/microsoft"
)

func testCredential(t *testing.T) microsoft.Credential {
	t.Helper()

	cred, err := microsoft.NewCredential("conn-1", testRefresh)
	if err != nil {
		t.Fatalf("new credential: %v", err)
	}

	return cred
}

func TestNewCredential_Refusals(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		connection string
		refresh    string
	}{
		{name: "no connection", refresh: testRefresh},
		{name: "no refresh token", connection: "conn-1"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, err := microsoft.NewCredential(tc.connection, tc.refresh)
			if !errors.Is(err, provider.ErrCredentialMissing) {
				t.Fatalf("got %v, want ErrCredentialMissing", err)
			}
		})
	}
}

func TestCredential_CarriesNoTokenIntoAMessage(t *testing.T) {
	t.Parallel()

	cred := testCredential(t)

	for _, rendered := range []string{
		cred.String(),
		fmt.Sprintf("%v", cred),
		fmt.Sprintf("%+v", cred),
		fmt.Sprintf("%#v", cred),
		fmt.Sprint(cred),
	} {
		if strings.Contains(rendered, testRefresh) {
			t.Fatalf("a rendered credential carries the refresh token: %s", rendered)
		}
	}
}

func TestCredential_CarriesNoTokenIntoALogLine(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	slog.New(slog.NewJSONHandler(&out, nil)).Info("connection read", "credential", testCredential(t))

	if strings.Contains(out.String(), testRefresh) {
		t.Fatalf("the log line carries the refresh token: %s", out.String())
	}
	if !strings.Contains(out.String(), "conn-1") {
		t.Errorf("the log line names no connection: %s", out.String())
	}
}

func TestCredential_CarriesNoTokenIntoAnUnrelatedMarshal(t *testing.T) {
	t.Parallel()

	out, err := json.Marshal(struct {
		Credential microsoft.Credential `json:"credential"`
	}{Credential: testCredential(t)})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(out), testRefresh) {
		t.Fatalf("an unrelated marshal carries the refresh token: %s", out)
	}
}

func TestOAuthConfig_CarriesNoSecretIntoAMessageOrALogLine(t *testing.T) {
	t.Parallel()

	cfg := microsoft.OAuthConfig{ClientID: testClientID, ClientSecret: testClientSecret, RedirectURL: testRedirect}

	var out bytes.Buffer
	slog.New(slog.NewJSONHandler(&out, nil)).Info("configured", "oauth", cfg)

	for _, rendered := range []string{
		cfg.String(), fmt.Sprintf("%v", cfg), fmt.Sprintf("%+v", cfg), fmt.Sprintf("%#v", cfg), out.String(),
	} {
		if strings.Contains(rendered, testClientSecret) {
			t.Fatalf("a rendered config carries the client secret: %s", rendered)
		}
	}
}

func TestConnector_CarriesNoSecretIntoAMessageOrALogLine(t *testing.T) {
	t.Parallel()

	// A rotation puts a refresh token and an access token into the cache,
	// next to the client secret the connector holds.
	s := newFakeServer()
	c, cred := newConnector(t, s, microsoft.WithRotation(func(context.Context, microsoft.Credential) error { return nil }))
	s.on(http.MethodPost, tokenEndpoint, tokenGrant(grantedScope, testRotated))
	s.on(http.MethodGet, calendarsURL, reply(http.StatusOK, emptyList))
	if _, err := c.Calendars(context.Background(), cred); err != nil {
		t.Fatalf("calendars: %v", err)
	}

	var out bytes.Buffer
	slog.New(slog.NewJSONHandler(&out, nil)).Info("connected", "connector", c)

	rendered := []string{
		c.String(), fmt.Sprintf("%v", c), fmt.Sprintf("%+v", c), fmt.Sprintf("%#v", c),
		fmt.Sprintf("%v", []*microsoft.Connector{c}), fmt.Sprintf("%+v", struct{ C *microsoft.Connector }{c}),
		out.String(),
	}
	for _, secret := range []string{testClientSecret, testRefresh, testRotated, testAccessToken} {
		for _, text := range rendered {
			if strings.Contains(text, secret) {
				t.Fatalf("a rendered connector carries %q: %s", secret, text)
			}
		}
	}
}

func TestEncodeCredential_RoundTrip(t *testing.T) {
	t.Parallel()

	raw, err := microsoft.EncodeCredential(testCredential(t))
	if err != nil {
		t.Fatalf("encode: %v", err)
	}

	back, err := microsoft.DecodeCredential("conn-2", raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if back.Connection() != "conn-2" || back.Provider() != microsoft.ID {
		t.Errorf("decoded %v", back)
	}

	// The decoded credential is the same grant: encoding it again gives
	// the bytes it was read from.
	again, err := microsoft.EncodeCredential(back)
	if err != nil {
		t.Fatalf("encode again: %v", err)
	}
	if !bytes.Equal(raw, again) {
		t.Errorf("a decoded credential encodes to other bytes")
	}
}

func TestDecodeCredential_Refusals(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		connection string
		raw        string
		want       error
	}{
		{name: "not json", connection: "conn-1", raw: "not-json " + testRefresh, want: microsoft.ErrMalformedCredential},
		{name: "no refresh token", connection: "conn-1", raw: `{}`, want: provider.ErrCredentialMissing},
		{name: "no connection", raw: `{"refresh_token":"x"}`, want: provider.ErrCredentialMissing},
		{name: "empty", connection: "conn-1", raw: ``, want: microsoft.ErrMalformedCredential},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, err := microsoft.DecodeCredential(tc.connection, []byte(tc.raw))
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if err != nil && strings.Contains(err.Error(), testRefresh) {
				t.Fatal("the error carries the refresh token")
			}
		})
	}
}

func TestConnector_DecodeCredentialIsReachableThroughTheDecoderInterface(t *testing.T) {
	t.Parallel()

	var c any = microsoft.New()

	decoder, ok := c.(provider.CredentialDecoder)
	if !ok {
		t.Fatal("the connector does not implement CredentialDecoder")
	}
	raw, err := microsoft.EncodeCredential(testCredential(t))
	if err != nil {
		t.Fatalf("encode: %v", err)
	}

	cred, err := decoder.DecodeCredential("conn-9", raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if cred.Connection() != "conn-9" || cred.Provider() != microsoft.ID {
		t.Errorf("decoded %v", cred)
	}

	cred, err = decoder.DecodeCredential("conn-9", []byte("garbage"))
	if err == nil || cred != nil {
		t.Errorf("garbage decoded to %v, %v", cred, err)
	}
}

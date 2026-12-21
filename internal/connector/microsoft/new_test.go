// SPDX-License-Identifier: Elastic-2.0

package microsoft_test

import (
	"strings"
	"testing"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector/microsoft"
)

func TestNewAddresses(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		cfg           config.Microsoft
		wantLogin     string
		wantGraph     string
		wantAuthority string
	}{
		{
			"defaults",
			config.Microsoft{ClientID: "id", Tenant: "common"},
			microsoft.DefaultLoginURL, microsoft.DefaultGraphURL,
			"https://login.microsoftonline.com/common/oauth2/v2.0/authorize?",
		},
		{
			"stand-in",
			config.Microsoft{
				ClientID: "id", Tenant: "contoso",
				AuthURL:  "http://localhost:8091/common/oauth2/v2.0/authorize",
				LoginURL: "http://stub:8091", GraphURL: "http://stub:8091/v1.0",
			},
			"http://stub:8091", "http://stub:8091/v1.0",
			"http://localhost:8091/common/oauth2/v2.0/authorize?",
		},
		{
			"login address only",
			config.Microsoft{ClientID: "id", Tenant: "contoso", LoginURL: "http://stub:8091/"},
			"http://stub:8091/", microsoft.DefaultGraphURL,
			"http://stub:8091/contoso/oauth2/v2.0/authorize?",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p := microsoft.New(tt.cfg, "http://localhost:8080/cb")
			if p.LoginURL != tt.wantLogin || p.GraphURL != tt.wantGraph {
				t.Errorf("LoginURL, GraphURL = %q, %q; want %q, %q", p.LoginURL, p.GraphURL, tt.wantLogin, tt.wantGraph)
			}
			if got := p.AuthCodeURL("st", "verifier"); !strings.HasPrefix(got, tt.wantAuthority) {
				t.Errorf("AuthCodeURL = %q, want prefix %q", got, tt.wantAuthority)
			}
		})
	}
}

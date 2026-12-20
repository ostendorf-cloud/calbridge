// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"testing"
	"time"
)

func TestIANAZone(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in     string
		want   string
		wantOK bool
	}{
		{"W. Europe Standard Time", "Europe/Berlin", true},
		{"UTC", "Etc/UTC", true},
		{"Europe/Paris", "Europe/Paris", true},
		{"tzone://Microsoft/Custom", "", false},
		{"Customized Time Zone", "", false},
		{"", "", false},
		{"Local", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			t.Parallel()
			got, ok := IANAZone(tt.in)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("IANAZone(%q) = %q, %v; want %q, %v", tt.in, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestEveryGeneratedZoneLoads(t *testing.T) {
	t.Parallel()

	if len(windowsZones) < 100 {
		t.Fatalf("table has %d entries", len(windowsZones))
	}
	for name, iana := range windowsZones {
		if _, err := time.LoadLocation(iana); err != nil {
			t.Errorf("%q maps to %q: %v", name, iana, err)
		}
	}
}

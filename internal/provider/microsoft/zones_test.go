// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package microsoft_test

import (
	"errors"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider/microsoft"
)

func TestIANAZoneOf(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		want    string
		wantErr error
	}{
		{name: "central europe with daylight saving", input: "W. Europe Standard Time", want: "Europe/Berlin"},
		{name: "romance zone", input: "Romance Standard Time", want: "Europe/Paris"},
		{name: "gmt zone is London", input: "GMT Standard Time", want: "Europe/London"},
		{name: "us pacific", input: "Pacific Standard Time", want: "America/Los_Angeles"},
		{name: "india", input: "India Standard Time", want: "Asia/Kolkata"},
		{name: "utc", input: "UTC", want: "UTC"},
		{name: "unknown windows name", input: "Mars Standard Time", wantErr: microsoft.ErrUnknownZone},
		{name: "an iana name is not a windows name", input: "Europe/Berlin", wantErr: microsoft.ErrUnknownZone},
		{name: "empty name", input: "", wantErr: microsoft.ErrUnknownZone},
		{name: "custom zone name", input: "tzone://Microsoft/Custom", wantErr: microsoft.ErrUnknownZone},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := microsoft.IANAZoneOf(tt.input)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("zone = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestWindowsZoneOf(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		want    string
		wantErr error
	}{
		{name: "the default zone of a windows name", input: "Europe/Berlin", want: "W. Europe Standard Time"},
		{name: "a further zone of the same windows name", input: "Europe/Vienna", want: "W. Europe Standard Time"},
		{name: "a further zone of another windows name", input: "Europe/Prague", want: "Central Europe Standard Time"},
		{name: "utc", input: "UTC", want: "UTC"},
		{name: "etc utc is utc", input: "Etc/UTC", want: "UTC"},
		{name: "a zone with no counterpart", input: "Europe/Tiraspol", wantErr: microsoft.ErrUnknownZone},
		{name: "a name no database holds", input: "Nowhere/Atlantis", wantErr: microsoft.ErrUnknownZone},
		{name: "empty zone", input: "", wantErr: microsoft.ErrUnknownZone},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := microsoft.WindowsZoneOf(tt.input)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("zone = %q, want %q", got, tt.want)
			}
		})
	}
}

// Every table entry has to load and round trip. A typo in a zone name
// would otherwise surface as a refused event in production.
func TestZoneTables(t *testing.T) {
	t.Parallel()

	windows, extra := microsoft.ZoneTables()

	seen := map[string]string{}
	for name, zone := range windows {
		if _, err := time.LoadLocation(zone); err != nil {
			t.Errorf("windows zone %q names an iana zone that does not load: %s", name, zone)
		}
		if other, dup := seen[zone]; dup {
			t.Errorf("windows zones %q and %q share the iana zone %s", name, other, zone)
		}
		seen[zone] = name

		back, err := microsoft.WindowsZoneOf(zone)
		if err != nil || back != name {
			t.Errorf("iana zone %s translates back to %q (%v), want %q", zone, back, err, name)
		}
	}

	for zone, name := range extra {
		if _, err := time.LoadLocation(zone); err != nil {
			t.Errorf("further zone %s does not load", zone)
		}
		if _, known := windows[name]; !known && name != "UTC" {
			t.Errorf("further zone %s names the unlisted windows zone %q", zone, name)
		}
		if _, dup := seen[zone]; dup {
			t.Errorf("further zone %s is a default zone already", zone)
		}
	}
}

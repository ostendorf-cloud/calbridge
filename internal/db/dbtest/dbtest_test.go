// SPDX-License-Identifier: Elastic-2.0

package dbtest

import "testing"

func TestOnlyFuzzing(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		fuzz string
		run  string
		want bool
	}{
		{name: "fuzz without unit tests", fuzz: "^FuzzX$", run: "^$", want: true},
		{name: "plain fuzz runs the unit tests", fuzz: "^FuzzX$"},
		{name: "no test selected and no fuzz", run: "^$"},
		{name: "ordinary run"},
		{name: "fuzz with selected unit tests", fuzz: "^FuzzX$", run: "TestX"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := onlyFuzzing(tt.fuzz, tt.run); got != tt.want {
				t.Errorf("onlyFuzzing(%q, %q) = %t, want %t", tt.fuzz, tt.run, got, tt.want)
			}
		})
	}
}

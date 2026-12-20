// SPDX-License-Identifier: Elastic-2.0

package microsoft

import "time"

// IANAZone returns the IANA name of a time zone name of Graph. A Windows name goes
// through the generated table, an IANA name that the system knows passes through.
// Anything else, for example tzone://Microsoft/Custom, gives false.
func IANAZone(name string) (string, bool) {
	if iana, ok := windowsZones[name]; ok {
		return iana, true
	}
	if name == "" || name == "Local" {
		return "", false
	}
	if _, err := time.LoadLocation(name); err != nil {
		return "", false
	}
	return name, true
}

// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"fmt"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
)

// Graph names a time zone the way Windows does, such as "W. Europe Standard
// Time". The normalised event carries IANA names only, so this file is the
// one place the two catalogues meet. No Windows name leaves this package.
//
// The table is data this package owns. It is typed after the default
// mapping of the Unicode CLDR windowsZones file, the entry for the
// territory "001", and nothing builds it at run time from what the API
// returns.
//
// A zone with no entry is refused with ErrUnknownZone. The two lookups never
// guess a zone, because reading a wall time in the wrong zone moves an event
// by the offset difference and looks exactly like the sync working. A
// caller that holds an exact instant falls back to UTC, which names the same
// moment. A Windows zone whose default IANA zone the author could not
// confirm is left out on purpose, and so is one that Graph names with a
// custom definition.

// ErrUnknownZone reports a time zone this connector holds no translation
// for, in either direction. It wraps provider.ErrInvalidEvent, so a caller
// that cannot fall back treats the event as one it cannot read.
var ErrUnknownZone = fmt.Errorf("microsoft time zone has no known counterpart: %w", provider.ErrInvalidEvent)

// utcZone is the one zone name both catalogues share.
const utcZone = "UTC"

// windowsZones maps a Windows zone name to the IANA zone it stands for.
var windowsZones = map[string]string{
	"AUS Central Standard Time":       "Australia/Darwin",
	"AUS Eastern Standard Time":       "Australia/Sydney",
	"Afghanistan Standard Time":       "Asia/Kabul",
	"Alaskan Standard Time":           "America/Anchorage",
	"Aleutian Standard Time":          "America/Adak",
	"Altai Standard Time":             "Asia/Barnaul",
	"Arab Standard Time":              "Asia/Riyadh",
	"Arabian Standard Time":           "Asia/Dubai",
	"Arabic Standard Time":            "Asia/Baghdad",
	"Argentina Standard Time":         "America/Argentina/Buenos_Aires",
	"Astrakhan Standard Time":         "Europe/Astrakhan",
	"Atlantic Standard Time":          "America/Halifax",
	"Aus Central W. Standard Time":    "Australia/Eucla",
	"Azerbaijan Standard Time":        "Asia/Baku",
	"Azores Standard Time":            "Atlantic/Azores",
	"Bahia Standard Time":             "America/Bahia",
	"Bangladesh Standard Time":        "Asia/Dhaka",
	"Belarus Standard Time":           "Europe/Minsk",
	"Bougainville Standard Time":      "Pacific/Bougainville",
	"Canada Central Standard Time":    "America/Regina",
	"Cape Verde Standard Time":        "Atlantic/Cape_Verde",
	"Caucasus Standard Time":          "Asia/Yerevan",
	"Cen. Australia Standard Time":    "Australia/Adelaide",
	"Central America Standard Time":   "America/Guatemala",
	"Central Brazilian Standard Time": "America/Cuiaba",
	"Central Europe Standard Time":    "Europe/Budapest",
	"Central European Standard Time":  "Europe/Warsaw",
	"Central Pacific Standard Time":   "Pacific/Guadalcanal",
	"Central Standard Time":           "America/Chicago",
	"Central Standard Time (Mexico)":  "America/Mexico_City",
	"China Standard Time":             "Asia/Shanghai",
	"Cuba Standard Time":              "America/Havana",
	"Dateline Standard Time":          "Etc/GMT+12",
	"E. Africa Standard Time":         "Africa/Nairobi",
	"E. Australia Standard Time":      "Australia/Brisbane",
	"E. Europe Standard Time":         "Europe/Chisinau",
	"E. South America Standard Time":  "America/Sao_Paulo",
	"Easter Island Standard Time":     "Pacific/Easter",
	"Eastern Standard Time":           "America/New_York",
	"Eastern Standard Time (Mexico)":  "America/Cancun",
	"Egypt Standard Time":             "Africa/Cairo",
	"Ekaterinburg Standard Time":      "Asia/Yekaterinburg",
	"FLE Standard Time":               "Europe/Kiev",
	"Fiji Standard Time":              "Pacific/Fiji",
	"GMT Standard Time":               "Europe/London",
	"GTB Standard Time":               "Europe/Bucharest",
	"Georgian Standard Time":          "Asia/Tbilisi",
	"Greenwich Standard Time":         "Atlantic/Reykjavik",
	"Haiti Standard Time":             "America/Port-au-Prince",
	"Hawaiian Standard Time":          "Pacific/Honolulu",
	"India Standard Time":             "Asia/Kolkata",
	"Iran Standard Time":              "Asia/Tehran",
	"Israel Standard Time":            "Asia/Jerusalem",
	"Jordan Standard Time":            "Asia/Amman",
	"Kaliningrad Standard Time":       "Europe/Kaliningrad",
	"Korea Standard Time":             "Asia/Seoul",
	"Libya Standard Time":             "Africa/Tripoli",
	"Line Islands Standard Time":      "Pacific/Kiritimati",
	"Lord Howe Standard Time":         "Australia/Lord_Howe",
	"Magadan Standard Time":           "Asia/Magadan",
	"Marquesas Standard Time":         "Pacific/Marquesas",
	"Mauritius Standard Time":         "Indian/Mauritius",
	"Middle East Standard Time":       "Asia/Beirut",
	"Montevideo Standard Time":        "America/Montevideo",
	"Morocco Standard Time":           "Africa/Casablanca",
	"Mountain Standard Time":          "America/Denver",
	"Myanmar Standard Time":           "Asia/Yangon",
	"N. Central Asia Standard Time":   "Asia/Novosibirsk",
	"Namibia Standard Time":           "Africa/Windhoek",
	"Nepal Standard Time":             "Asia/Kathmandu",
	"New Zealand Standard Time":       "Pacific/Auckland",
	"Newfoundland Standard Time":      "America/St_Johns",
	"Norfolk Standard Time":           "Pacific/Norfolk",
	"North Asia East Standard Time":   "Asia/Irkutsk",
	"North Asia Standard Time":        "Asia/Krasnoyarsk",
	"North Korea Standard Time":       "Asia/Pyongyang",
	"Omsk Standard Time":              "Asia/Omsk",
	"Pacific SA Standard Time":        "America/Santiago",
	"Pacific Standard Time":           "America/Los_Angeles",
	"Pacific Standard Time (Mexico)":  "America/Tijuana",
	"Pakistan Standard Time":          "Asia/Karachi",
	"Paraguay Standard Time":          "America/Asuncion",
	"Romance Standard Time":           "Europe/Paris",
	"Russia Time Zone 3":              "Europe/Samara",
	"Russian Standard Time":           "Europe/Moscow",
	"SA Eastern Standard Time":        "America/Cayenne",
	"SA Pacific Standard Time":        "America/Bogota",
	"SA Western Standard Time":        "America/La_Paz",
	"SE Asia Standard Time":           "Asia/Bangkok",
	"Saint Pierre Standard Time":      "America/Miquelon",
	"Sakhalin Standard Time":          "Asia/Sakhalin",
	"Samoa Standard Time":             "Pacific/Apia",
	"Sao Tome Standard Time":          "Africa/Sao_Tome",
	"Saratov Standard Time":           "Europe/Saratov",
	"Singapore Standard Time":         "Asia/Singapore",
	"South Africa Standard Time":      "Africa/Johannesburg",
	"Sri Lanka Standard Time":         "Asia/Colombo",
	"Sudan Standard Time":             "Africa/Khartoum",
	"Syria Standard Time":             "Asia/Damascus",
	"Taipei Standard Time":            "Asia/Taipei",
	"Tasmania Standard Time":          "Australia/Hobart",
	"Tocantins Standard Time":         "America/Araguaina",
	"Tokyo Standard Time":             "Asia/Tokyo",
	"Tomsk Standard Time":             "Asia/Tomsk",
	"Tonga Standard Time":             "Pacific/Tongatapu",
	"Transbaikal Standard Time":       "Asia/Chita",
	"Turkey Standard Time":            "Europe/Istanbul",
	"Turks And Caicos Standard Time":  "America/Grand_Turk",
	"US Eastern Standard Time":        "America/Indiana/Indianapolis",
	"US Mountain Standard Time":       "America/Phoenix",
	"UTC+12":                          "Etc/GMT-12",
	"UTC+13":                          "Etc/GMT-13",
	"UTC-02":                          "Etc/GMT+2",
	"UTC-08":                          "Etc/GMT+8",
	"UTC-09":                          "Etc/GMT+9",
	"UTC-11":                          "Etc/GMT+11",
	"Ulaanbaatar Standard Time":       "Asia/Ulaanbaatar",
	"Venezuela Standard Time":         "America/Caracas",
	"Vladivostok Standard Time":       "Asia/Vladivostok",
	"Volgograd Standard Time":         "Europe/Volgograd",
	"W. Australia Standard Time":      "Australia/Perth",
	"W. Central Africa Standard Time": "Africa/Lagos",
	"W. Europe Standard Time":         "Europe/Berlin",
	"W. Mongolia Standard Time":       "Asia/Hovd",
	"West Asia Standard Time":         "Asia/Tashkent",
	"West Bank Standard Time":         "Asia/Hebron",
	"West Pacific Standard Time":      "Pacific/Port_Moresby",
	"Yakutsk Standard Time":           "Asia/Yakutsk",
	"Yukon Standard Time":             "America/Whitehorse",
}

// alsoWindowsZone maps a further IANA zone to the Windows zone that carries
// it. The default table has one IANA zone per Windows zone, so a source
// event in Europe/Vienna would otherwise have no name to be written under.
// Only zones whose Windows counterpart is not in doubt are listed. Any other
// IANA zone is refused on write.
var alsoWindowsZone = map[string]string{
	"Europe/Amsterdam":     "W. Europe Standard Time",
	"Europe/Andorra":       "W. Europe Standard Time",
	"Europe/Busingen":      "W. Europe Standard Time",
	"Europe/Gibraltar":     "W. Europe Standard Time",
	"Europe/Luxembourg":    "W. Europe Standard Time",
	"Europe/Malta":         "W. Europe Standard Time",
	"Europe/Monaco":        "W. Europe Standard Time",
	"Europe/Oslo":          "W. Europe Standard Time",
	"Europe/Rome":          "W. Europe Standard Time",
	"Europe/Stockholm":     "W. Europe Standard Time",
	"Europe/Vaduz":         "W. Europe Standard Time",
	"Europe/Vatican":       "W. Europe Standard Time",
	"Europe/Vienna":        "W. Europe Standard Time",
	"Europe/Zurich":        "W. Europe Standard Time",
	"Europe/Belgrade":      "Central Europe Standard Time",
	"Europe/Bratislava":    "Central Europe Standard Time",
	"Europe/Ljubljana":     "Central Europe Standard Time",
	"Europe/Podgorica":     "Central Europe Standard Time",
	"Europe/Prague":        "Central Europe Standard Time",
	"Europe/Sarajevo":      "Central European Standard Time",
	"Europe/Skopje":        "Central European Standard Time",
	"Europe/Zagreb":        "Central European Standard Time",
	"Europe/Brussels":      "Romance Standard Time",
	"Europe/Copenhagen":    "Romance Standard Time",
	"Europe/Madrid":        "Romance Standard Time",
	"Europe/Dublin":        "GMT Standard Time",
	"Europe/Lisbon":        "GMT Standard Time",
	"Europe/Athens":        "GTB Standard Time",
	"Europe/Helsinki":      "FLE Standard Time",
	"Europe/Kyiv":          "FLE Standard Time",
	"Europe/Riga":          "FLE Standard Time",
	"Europe/Sofia":         "FLE Standard Time",
	"Europe/Tallinn":       "FLE Standard Time",
	"Europe/Vilnius":       "FLE Standard Time",
	"America/Detroit":      "Eastern Standard Time",
	"America/Toronto":      "Eastern Standard Time",
	"America/Winnipeg":     "Central Standard Time",
	"America/Edmonton":     "Mountain Standard Time",
	"America/Vancouver":    "Pacific Standard Time",
	"Australia/Melbourne":  "AUS Eastern Standard Time",
	"Asia/Calcutta":        "India Standard Time",
	"America/Indianapolis": "US Eastern Standard Time",
	"America/Buenos_Aires": "Argentina Standard Time",
	"Asia/Rangoon":         "Myanmar Standard Time",
	"Asia/Katmandu":        "Nepal Standard Time",
	"Etc/UTC":              utcZone,
	"Etc/GMT":              utcZone,
	"GMT":                  utcZone,
}

// ianaZoneOf returns the IANA zone a zone name Graph used stands for. UTC is
// the same in both catalogues. A name that is an IANA zone already is not
// accepted: Graph speaks Windows names, so one that is not in the table is
// a name this connector has not seen.
func ianaZoneOf(name string) (string, error) {
	if name == utcZone {
		return utcZone, nil
	}
	if zone, ok := windowsZones[name]; ok {
		return zone, nil
	}

	return "", fmt.Errorf("zone %q: %w", name, ErrUnknownZone)
}

// windowsZoneOf returns the Windows zone name Graph is written with for an
// IANA zone. The zone has to load, so a name the process cannot resolve is
// refused too.
func windowsZoneOf(zone string) (string, error) {
	if zone == utcZone {
		return utcZone, nil
	}
	if _, err := time.LoadLocation(zone); err != nil {
		return "", fmt.Errorf("zone %q: %w", zone, ErrUnknownZone)
	}
	if name, ok := alsoWindowsZone[zone]; ok {
		return name, nil
	}
	for name, iana := range windowsZones {
		if iana == zone {
			return name, nil
		}
	}

	return "", fmt.Errorf("zone %q: %w", zone, ErrUnknownZone)
}

// SPDX-License-Identifier: Elastic-2.0

package share

import (
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/config"
)

func TestOfferMessage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ locale, expiry, level, legal, action string }{
		{"en", "March 1, 2027", "Busy", "Privacy", "View invitation"},
		{"de", "1. März 2027", "Beschäftigt", "Datenschutz", "Freigabe ansehen"},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			s := Service{AppURL: "https://app.example.com/", Footer: config.OfferFooter{OperatorName: "Example & Co", PrivacyURL: "https://example.com/privacy"}}
			deadline := time.Date(2027, 3, 2, 0, 5, 6, 0, time.FixedZone("CET", 3600))
			for _, origin := range []string{"https://app.example.com/", "http://localhost:3000"} {
				s.AppURL = origin
				msg, err := s.offerMessage(tc.locale, "<Alex>", "to@example.com", "dummy", "<Team>\r\n& "+strings.Repeat("ü", 90), "unknown", deadline)
				if err != nil {
					t.Fatal(err)
				}
				link := Link(origin, "dummy")
				for _, want := range []string{"Calbridge", tc.expiry, tc.level, tc.legal, tc.action, link, s.Footer.PrivacyURL} {
					if !strings.Contains(msg.Text, want) || (msg.HTML != "" && !strings.Contains(msg.HTML, want)) {
						t.Errorf("missing %q", want)
					}
				}
				if !strings.Contains(msg.Text, "<Alex>") || !strings.Contains(msg.Text, "Example & Co") || strings.Contains(msg.Text, "Impr") {
					t.Error("wrong plain text or footer")
				}
				want := "<Team> & " + strings.Repeat("ü", 70) + "…"
				if !strings.Contains(msg.Text, want) || (msg.HTML != "" && (!strings.Contains(msg.HTML, "&lt;Team&gt; &amp; "+strings.Repeat("ü", 70)+"…") || strings.Contains(msg.HTML, "<Team>"))) {
					t.Error("calendar name was not cleaned, shortened and escaped")
				}
				if strings.HasPrefix(origin, "http:") {
					if msg.HTML != "" {
						t.Error("HTTP offer has HTML")
					}
					continue
				}
				for _, want := range []string{"https://app.example.com/mail-mark.png", "#536400", "&lt;Alex&gt;", "Example &amp; Co"} {
					if !strings.Contains(msg.HTML, want) {
						t.Errorf("missing %q", want)
					}
				}
				if strings.Contains(msg.HTML, "<Alex>") || strings.Count(msg.HTML, `href="`+link+`"`) != 2 || strings.Contains(msg.HTML, ">"+link+"</a>") {
					t.Error("unsafe name or inconsistent links")
				}
			}
		})
	}
}

func TestOfferWithoutNamedSource(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"", "\r\n\t"} {
		s := Service{AppURL: "https://app.example.com"}
		msg, err := s.offerMessage("en", "Example Team", "to@example.com", "dummy", name, LevelTitle, time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(msg.Text, "Calendar:") || strings.Contains(msg.HTML, ">Calendar<") || !strings.Contains(msg.Text, "You can see: Times and titles") || !strings.Contains(msg.HTML, ">Open in browser</a>") {
			t.Error("unnamed offer should omit only the calendar row")
		}
	}
}

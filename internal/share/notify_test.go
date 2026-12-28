// SPDX-License-Identifier: Elastic-2.0

package share

import (
	"strings"
	"testing"
	"time"
)

func TestOfferMessageName(t *testing.T) {
	const link = "https://app.example.org/shares/accept"
	for locale, phrase := range map[string]string{"en": "on Calbridge.", "de": "auf Calbridge einen Kalender"} {
		msg := offerMessage(locale, "Alex", "a@example.org", link, LevelBusy, time.Time{})
		if !strings.Contains(msg.Text, phrase) || !strings.Contains(msg.Text, link) {
			t.Errorf("%s offer lacks the product name or link", locale)
		}
	}
}

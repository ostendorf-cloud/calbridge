// SPDX-License-Identifier: Elastic-2.0

package share

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/brand"
	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/calbridge/internal/mail"
)

// AcceptPath is the path of the page that accepts an offer. The token follows after a #, so it
// stays out of the logs of servers.
const AcceptPath = "/shares/accept"

// Link returns the address an offer is handed over as.
func Link(appURL, token string) string {
	return strings.TrimRight(appURL, "/") + AcceptPath + "#" + token
}

// notify sends the mail of an offer. The recipient's language is unknown, so the language of the
// offering account picks the text. The mail holds the name of the sender, the level in words,
// the link and the day the offer ends. It holds no event data.
func (s *Service) notify(ctx context.Context, q *sqlcgen.Queries, actor uuid.UUID, to, token string, level Level, expiresAt time.Time) error {
	if s.Mail == nil {
		return ErrNotify
	}
	account, err := q.GetAccount(ctx, actor)
	if err != nil {
		return fmt.Errorf("read account: %w", err)
	}
	name, err := q.SharedName(ctx, actor)
	if db.IsNoRows(err) {
		// A prepared database may still have pre-import owners.
		org, orgErr := q.GetPersonalOrganizationOfAccount(ctx, actor)
		name, err = org.Name, orgErr
	}
	if err != nil {
		return fmt.Errorf("read sender: %w", err)
	}
	return s.Mail.Send(ctx, offerMessage(account.Locale, cleanLine(name), to, Link(s.AppURL, token), level, expiresAt))
}

// cleanLine makes a name safe for the subject of a mail: no control character, no line break.
func cleanLine(name string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, name))
}

func offerMessage(locale, sender, to, link string, level Level, expiresAt time.Time) mail.Message {
	day := expiresAt.UTC().Format("2006-01-02")
	if locale == "en" {
		return mail.Message{
			To:      to,
			Subject: sender + " offers to share a calendar with you",
			Text: fmt.Sprintf(`%s offers to share a calendar with you on %s.

You would see %s.

To accept the offer, sign in and open this link:
%s

The offer is valid until %s (UTC). If you do not know the sender, ignore this mail.
`, sender, brand.Name, levelWords("en", level), link, day),
		}
	}
	return mail.Message{
		To:      to,
		Subject: sender + " möchte einen Kalender mit dir teilen",
		Text: fmt.Sprintf(`%s möchte auf %s einen Kalender mit dir teilen.

Du siehst dann %s.

Wenn du das Angebot annehmen willst, melde dich an und öffne diesen Link:
%s

Das Angebot gilt bis zum %s (UTC). Falls du den Absender nicht kennst, kannst du diese Mail ignorieren.
`, sender, brand.Name, levelWords("de", level), link, day),
	}
}

// levelWords says a level in words. An unknown level reads as the narrowest one.
func levelWords(locale string, level Level) string {
	words := map[Level]string{
		LevelBusy:    "nur die Zeiten, zu denen die Person beschäftigt ist",
		LevelTitle:   "die Termine mit Zeit und Titel",
		LevelDetails: "die Termine mit allen Angaben",
	}
	if locale == "en" {
		words = map[Level]string{
			LevelBusy:    "only the times when the other person is busy",
			LevelTitle:   "the times and titles of the events",
			LevelDetails: "all details of the events",
		}
	}
	if w, ok := words[level]; ok {
		return w
	}
	return words[LevelBusy]
}

// SPDX-License-Identifier: Elastic-2.0

package share

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/ostendorf-cloud/accounts-go/mailrender"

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

// The recipient’s locale is unknown, so the sender’s locale determines the language.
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
	msg, err := s.offerMessage(account.Locale, cleanLine(name), to, token, level, expiresAt)
	if err != nil {
		return ErrNotify
	}
	return s.Mail.Send(ctx, msg)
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

func (s *Service) offerMessage(locale, sender, to, token string, level Level, expiresAt time.Time) (mail.Message, error) {
	link := Link(s.AppURL, token)
	subject, content := offerCopy(locale, sender, level, expiresAt.UTC())
	content.Action.URL = link
	msg := mail.Message{To: to, Subject: subject}
	b := mailrender.Brand{Name: brand.Name, Operator: s.Footer.OperatorName, Accent: "#536400"}
	imprint, privacy := "Impressum", "Datenschutz"
	if locale == "en" {
		imprint, privacy = "Imprint", "Privacy policy"
	}
	if s.Footer.ImprintURL != "" {
		b.LegalLinks = append(b.LegalLinks, mailrender.Link{Label: imprint, URL: s.Footer.ImprintURL})
	}
	if s.Footer.PrivacyURL != "" {
		b.LegalLinks = append(b.LegalLinks, mailrender.Link{Label: privacy, URL: s.Footer.PrivacyURL})
	}

	// The renderer requires an HTTPS logo even on local HTTP installations.
	if strings.HasPrefix(strings.ToLower(s.AppURL), "http://") {
		blocks := append([]string{b.Name, content.Heading}, content.Paragraphs...)
		blocks = append(blocks, content.Action.Label+"\n"+link)
		blocks = append(blocks, content.Notes...)
		if b.Operator != "" {
			blocks = append(blocks, b.Operator)
		}
		for _, legal := range b.LegalLinks {
			blocks = append(blocks, legal.Label+"\n"+legal.URL)
		}
		msg.Text = strings.Join(blocks, "\n\n") + "\n"
		return msg, nil
	}
	b.LogoURL = strings.TrimRight(s.AppURL, "/") + "/apple-touch-icon.png"
	html, text, err := mailrender.Render(b, content)
	if err != nil {
		return mail.Message{}, ErrNotify
	}
	msg.HTML, msg.Text = html, text
	return msg, nil
}

func offerCopy(locale, sender string, level Level, deadline time.Time) (string, mailrender.Message) {
	if locale == "en" {
		subject := sender + " offers to share a calendar with you"
		return subject, mailrender.Message{
			Language: "en", Heading: "Calendar share offer",
			Paragraphs: []string{subject + ".", levelWords("en", level), "Sign in to " + brand.Name + " and open the offer to accept it."},
			Action:     mailrender.Link{Label: "Open offer"},
			Fallback:   "You can also copy this link into your browser.",
			Notes:      []string{"The offer expires on " + deadline.Format("January 2, 2006 at 15:04:05 UTC") + ".", "If you don’t know the sender, ignore this email."},
		}
	}
	months := [...]string{"", "Januar", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"}
	subject := sender + " möchte einen Kalender mit dir teilen"
	return subject, mailrender.Message{
		Language: "de", Heading: "Angebot für eine Kalenderfreigabe",
		Paragraphs: []string{subject + ".", levelWords("de", level), "Melde dich bei " + brand.Name + " an und öffne das Angebot, um die Freigabe anzunehmen."},
		Action:     mailrender.Link{Label: "Angebot öffnen"},
		Fallback:   "Du kannst diesen Link auch in deinen Browser kopieren.",
		Notes:      []string{fmt.Sprintf("Das Angebot gilt bis zum %d. %s %s.", deadline.Day(), months[deadline.Month()], deadline.Format("2006 um 15:04:05 UTC")), "Wenn du den Absender nicht kennst, ignoriere diese E-Mail."},
	}
}

func levelWords(locale string, level Level) string {
	words := map[Level]struct{ en, de string }{
		LevelTitle:   {"The Title level shows at most the times and titles of events.", "Mit der Stufe „Titel“ siehst du höchstens die Zeiten und Titel der Termine."},
		LevelDetails: {"The Details level shows at most the times, titles, descriptions and locations of events.", "Mit der Stufe „Details“ siehst du höchstens die Zeiten, Titel, Beschreibungen und Orte der Termine."},
		LevelBusy:    {"The Busy level shows only when the sender is busy.", "Mit der Stufe „Beschäftigt“ siehst du nur, wann der Absender beschäftigt ist."},
	}
	line, ok := words[level]
	if !ok {
		line = words[LevelBusy]
	}
	if locale == "en" {
		return line.en
	}
	return line.de
}

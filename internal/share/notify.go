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

func (s *Service) notifyOffer(ctx context.Context, actor, orgID uuid.UUID, offer Share, token, calendarName string) error {
	return db.InOrgTx(ctx, s.Pool, orgID, func(q *sqlcgen.Queries) error {
		// Hold the deletion lock through SMTP. The offer is already committed so its link can be used.
		if _, err := q.LockOrganization(ctx, orgID); err != nil {
			if db.IsNoRows(err) {
				return ErrNotFound
			}
			return fmt.Errorf("lock organization: %w", err)
		}
		if err := requireMember(ctx, q, orgID, actor); err != nil {
			return err
		}
		if _, err := q.LockShareForOrganization(ctx, sqlcgen.LockShareForOrganizationParams{
			OrganizationID: orgID,
			ID:             offer.ID,
		}); err != nil {
			if db.IsNoRows(err) {
				return ErrNotFound
			}
			return fmt.Errorf("lock share: %w", err)
		}
		if err := s.notify(ctx, q, actor, offer.ToEmail, token, calendarName, offer.Level, offer.ExpiresAt); err != nil {
			s.logger().WarnContext(ctx, "share offer mail failed", "share_id", offer.ID)
			return ErrNotify
		}
		return nil
	})
}

// The recipient’s locale is unknown, so the sender’s locale determines the language.
func (s *Service) notify(ctx context.Context, q *sqlcgen.Queries, actor uuid.UUID, to, token, calendarName string, level Level, expiresAt time.Time) error {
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
	msg, err := s.offerMessage(account.Locale, cleanLine(name), to, token, calendarName, level, expiresAt)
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

func (s *Service) offerMessage(locale, sender, to, token, calendarName string, level Level, expiresAt time.Time) (mail.Message, error) {
	link := Link(s.AppURL, token)
	content := offerCopy(locale, sender, calendarName, level, expiresAt.UTC())
	content.Action.URL = link
	msg := mail.Message{To: to, Subject: content.Heading}
	b := mailrender.Brand{Name: brand.Name, Operator: s.Footer.OperatorName, Accent: "#536400"}
	imprint, privacy := "Impressum", "Datenschutz"
	if locale == "en" {
		imprint, privacy = "Legal notice", "Privacy"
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
		for _, fact := range content.Facts {
			blocks = append(blocks, fact.Label+": "+fact.Value)
		}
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
	b.LogoURL = strings.TrimRight(s.AppURL, "/") + "/mail-mark.png"
	html, text, err := mailrender.Render(b, content)
	if err != nil {
		return mail.Message{}, ErrNotify
	}
	msg.HTML, msg.Text = html, text
	return msg, nil
}

func offerCopy(locale, sender, calendarName string, level Level, deadline time.Time) mailrender.Message {
	name := strings.Join(strings.Fields(cleanLine(calendarName)), " ")
	if chars := []rune(name); len(chars) > 80 {
		name = string(chars[:79]) + "…"
	}
	months := [...]string{"", "Januar", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"}
	label := "Kalender"
	content := mailrender.Message{
		Language: "de", Heading: sender + " teilt einen Kalender mit dir",
		Paragraphs: []string{"Nimm die Freigabe an, dann erscheinen die Termine in deinem Kalender."},
		Facts: []mailrender.Fact{
			{Label: "Du siehst", Value: levelWords("de", level)},
			{Label: "Gültig bis", Value: fmt.Sprintf("%d. %s %d", deadline.Day(), months[deadline.Month()], deadline.Year())},
		},
		Action:   mailrender.Link{Label: "Freigabe ansehen"},
		Fallback: "Link im Browser öffnen",
		Notes:    []string{"Du kennst den Absender nicht? Dann ignoriere diese E-Mail."},
	}
	if locale == "en" {
		label = "Calendar"
		content = mailrender.Message{
			Language: "en", Heading: sender + " is sharing a calendar with you",
			Paragraphs: []string{"Accept the invitation to see the events in your calendar."},
			Facts: []mailrender.Fact{
				{Label: "You can see", Value: levelWords("en", level)},
				{Label: "Expires", Value: deadline.Format("January 2, 2006")},
			},
			Action:   mailrender.Link{Label: "View invitation"},
			Fallback: "Open in browser",
			Notes:    []string{"If you don’t recognize the sender, ignore this email."},
		}
	}
	if name != "" {
		content.Facts = append([]mailrender.Fact{{Label: label, Value: name}}, content.Facts...)
	}
	return content
}

func levelWords(locale string, level Level) string {
	words := map[Level]struct{ en, de string }{
		LevelBusy:    {"Busy times only", "Nur Zeiten (Beschäftigt)"},
		LevelTitle:   {"Times and titles", "Zeiten und Titel"},
		LevelDetails: {"Times, titles, descriptions and locations", "Zeiten, Titel, Beschreibungen und Orte"},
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

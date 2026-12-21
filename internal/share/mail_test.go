// SPDX-License-Identifier: Elastic-2.0

package share_test

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/calbridge/internal/share"
)

func TestOfferSendsOneMailWithTheLink(t *testing.T) {
	e := newEnv(t, defaultLimits)
	a := e.person(t, "Anna Muster", "en")
	s, token := e.offer(t, a, "Ben@Example.org", share.LevelTitle)

	msgs := e.Mail.Messages()
	if len(msgs) != 1 {
		t.Fatalf("%d mails, want 1", len(msgs))
	}
	m := msgs[0]
	if m.To != "ben@example.org" {
		t.Errorf("To = %q", m.To)
	}
	if !strings.Contains(m.Subject, "Anna Muster") || !strings.Contains(m.Text, "Anna Muster") {
		t.Errorf("the sender's name is missing:\n%s\n%s", m.Subject, m.Text)
	}
	if want := "https://app.example.org/shares/accept#" + token; !strings.Contains(m.Text, want) {
		t.Errorf("the mail has no link %q:\n%s", want, m.Text)
	}
	if want := s.ExpiresAt.Format("2006-01-02"); !strings.Contains(m.Text, want) {
		t.Errorf("the mail has no expiry day %s:\n%s", want, m.Text)
	}
	if !strings.Contains(m.Text, "titles") {
		t.Errorf("the mail does not say the level in words:\n%s", m.Text)
	}
	// The link works.
	b := e.person(t, "Ben", "en")
	if _, err := e.Svc.Accept(t.Context(), b.Account, token); err != nil {
		t.Errorf("Accept with the token of the mail: %v", err)
	}
}

func TestTheLanguageOfTheMailIsTheSendersLocale(t *testing.T) {
	e := newEnv(t, defaultLimits)
	de := e.person(t, "Anna", "de")
	en := e.person(t, "Ben", "en")
	e.offer(t, de, "x@example.org", share.LevelDetails)
	e.offer(t, en, "x@example.org", share.LevelDetails)
	msgs := e.Mail.Messages()
	if !strings.Contains(msgs[0].Subject, "möchte einen Kalender") || !strings.Contains(msgs[0].Text, "Angebot") {
		t.Errorf("the German mail is not German:\n%s\n%s", msgs[0].Subject, msgs[0].Text)
	}
	if !strings.Contains(msgs[1].Subject, "offers to share") || !strings.Contains(msgs[1].Text, "details") {
		t.Errorf("the English mail is not English:\n%s\n%s", msgs[1].Subject, msgs[1].Text)
	}
}

func TestOnlyAnOfferSendsMail(t *testing.T) {
	e := newEnv(t, defaultLimits)
	a := e.person(t, "Anna", "en")
	b := e.person(t, "Ben", "en")
	s := e.shared(t, a, b, share.LevelBusy)
	if _, err := e.Svc.ChangeLevel(t.Context(), a.Account, a.Org, s.ID, share.LevelDetails); err != nil {
		t.Fatal(err)
	}
	if err := e.Svc.End(t.Context(), b.Account, b.Org, s.ID); err != nil {
		t.Fatal(err)
	}
	if n := len(e.Mail.Messages()); n != 1 {
		t.Errorf("%d mails, want 1: accept, level change and end send none", n)
	}
}

func TestAFailedMailLeavesTheOffer(t *testing.T) {
	e := newEnv(t, defaultLimits)
	a := e.person(t, "Anna", "en")
	e.Mail.SetErr(errors.New("smtp down"))

	s, err := e.Svc.Offer(t.Context(), a.Account, a.Org, "ben@example.org", share.LevelBusy)
	if !errors.Is(err, share.ErrNotify) {
		t.Fatalf("Offer = %v, want ErrNotify", err)
	}
	if s.State != share.StateProposed || s.ID.String() == "" {
		t.Errorf("the offer is not returned: %+v", s)
	}
	list, _ := e.Svc.List(t.Context(), a.Account, a.Org)
	if len(list) != 1 || list[0].ID != s.ID {
		t.Errorf("the offer is not stored: %+v", list)
	}
	if got := actions(e.audit(t, a)); len(got) != 1 || got[0] != share.ActionOffered {
		t.Errorf("audit = %v", got)
	}
}

func TestWithoutAMailSenderTheOfferStaysAndSaysSo(t *testing.T) {
	e := newEnv(t, defaultLimits)
	e.Svc.Mail = nil
	a := e.person(t, "Anna", "en")
	if _, err := e.Svc.Offer(t.Context(), a.Account, a.Org, "ben@example.org", share.LevelBusy); !errors.Is(err, share.ErrNotify) {
		t.Errorf("Offer = %v, want ErrNotify", err)
	}
	if n := count(t, e.Owner, `SELECT count(*) FROM shares`); n != 1 {
		t.Errorf("%d shares", n)
	}
}

func TestLogLinesHoldNoAddressAndNoToken(t *testing.T) {
	e := newEnv(t, defaultLimits)
	var logs bytes.Buffer
	e.Svc.Logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	a := e.person(t, "Anna", "en")
	e.Mail.SetErr(errors.New("down"))
	if _, err := e.Svc.Offer(t.Context(), a.Account, a.Org, "secret.person@example.org", share.LevelBusy); !errors.Is(err, share.ErrNotify) {
		t.Fatal(err)
	}
	if logs.Len() == 0 {
		t.Fatal("the failure was not logged")
	}
	if strings.Contains(logs.String(), "secret.person") || strings.Contains(logs.String(), "shares/accept") {
		t.Errorf("the log holds the address or the link:\n%s", logs.String())
	}
}

func TestAMailNameWithALineBreakDoesNotBreakTheSubject(t *testing.T) {
	e := newEnv(t, defaultLimits)
	a := e.person(t, "Anna\r\nBcc: x@example.org", "en")
	if _, err := e.Svc.Offer(t.Context(), a.Account, a.Org, "ben@example.org", share.LevelBusy); err != nil {
		t.Fatalf("Offer: %v", err)
	}
	if m := e.Mail.Messages()[0]; strings.ContainsAny(m.Subject, "\r\n") {
		t.Errorf("Subject = %q", m.Subject)
	}
}

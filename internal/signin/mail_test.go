// SPDX-License-Identifier: Elastic-2.0

package signin

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	accounts "github.com/ostendorf-cloud/accounts-go"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
	"github.com/ostendorf-cloud/calbridge/internal/mail/mailtest"
)

func TestEmailSignupLanguage(t *testing.T) {
	const origin = "https://app.example.org"
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, dbtest.APIURL(dbtest.NewMigrated(t)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	s, err := New(ctx, pool, nil, config.Config{AppURL: origin, SMTP: config.SMTP{Host: "smtp.example.org"}}, func(context.Context, string) bool { return true }, nil)
	if err != nil {
		t.Fatal(err)
	}
	inbox := &mailtest.Recorder{}
	s.mailConfig.Mail = delivery{inbox, origin}
	s.mailConfig.Submit = func(work func(context.Context)) bool { work(ctx); return true }
	s.Shared, err = s.Shared.WithMail(s.mailConfig)
	if err != nil {
		t.Fatal(err)
	}
	const session = "__Host-calbridge_session"
	h, err := s.Handler(origin, session, "__Host-calbridge_csrf")
	if err != nil {
		t.Fatal(err)
	}
	post := func(path, language, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequestWithContext(ctx, "POST", origin+"/v1/email-sign-ins"+path, strings.NewReader(body))
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept-Language", language)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("email sign-in %s returned %d, want %d", path, w.Code, status)
		}
		return w
	}
	email := "first@example.org"
	invitation, err := s.Shared.CreateServerInvitation(ctx, accounts.InvitationInput{Delivery: "link", Email: &email, ExpiresAt: time.Now().UTC().Add(time.Hour), Inviter: "calbridge", Purpose: "calbridge", Payload: []byte("{}")})
	if err != nil {
		t.Fatal(err)
	}
	_, token, _ := strings.Cut(*invitation.Link, "#")
	for _, language := range []string{"en-US", "de-DE"} {
		body := `{"email":"first@example.org"}`
		if language == "en-US" {
			body = `{"email":"first@example.org","invited_signup":{"token":"` + token + `"}}`
		}
		before := len(inbox.Messages())
		post("", language, body, 202)
		messages := inbox.Messages()
		if len(messages) != before+1 {
			t.Fatal("missing sign-in link")
		}
		_, proof, ok := strings.Cut(messages[before].Text, origin+"/account-mail?action=mailLogin&locale="+language+"#")
		if !ok {
			t.Fatal("wrong sign-in language")
		}
		w := post("/confirm", language, `{"token":"`+strings.TrimSpace(proof)+`"}`, 200)
		var value string
		for _, cookie := range w.Result().Cookies() {
			if cookie.Name == session {
				value = cookie.Value
			}
		}
		person, err := s.Authenticate(ctx, value)
		if err != nil || person.Locale != "en" {
			t.Fatalf("account language after %s link = %q, err %v", language, person.Locale, err)
		}
	}
}

func TestSignInLink(t *testing.T) {
	t.Parallel()
	for _, tag := range []string{"en-US", "de-DE"} {
		t.Run(tag, func(t *testing.T) {
			t.Parallel()
			ctx := context.WithValue(t.Context(), englishSignup{}, tag == "en-US")
			inbox := &mailtest.Recorder{}
			d := delivery{inbox, "https://app.example.org"}
			if err := d.Send(ctx, accounts.Message{Purpose: accounts.EmailSignIn, Token: "fixture"}); err != nil {
				t.Fatal(err)
			}
			if !strings.HasSuffix(inbox.Messages()[0].Text, "https://app.example.org/account-mail?action=mailLogin&locale="+tag+"#fixture") {
				t.Fatal("missing localized sign-in link")
			}
		})
	}
}

func TestAccountMailLinks(t *testing.T) {
	t.Parallel()
	for purpose, action := range map[accounts.MailPurpose]string{
		accounts.Confirmation: "confirmEmail", accounts.PasswordReset: "reset",
	} {
		inbox := &mailtest.Recorder{}
		d := delivery{inbox, "https://app.example.org"}
		if err := d.Send(t.Context(), accounts.Message{Purpose: purpose, Token: "fixture"}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(inbox.Messages()[0].Text, "https://app.example.org/account-mail?action="+action+"#fixture") {
			t.Errorf("missing %s link", action)
		}
	}
}

func TestDeletionMail(t *testing.T) {
	t.Parallel()
	for _, english := range []bool{false, true} {
		ctx := context.WithValue(t.Context(), englishSignup{}, english)
		inbox := &mailtest.Recorder{}
		d := delivery{inbox, "https://app.example.org"}
		for _, purpose := range []accounts.MailPurpose{accounts.DeletionConfirmation, accounts.DeletionCompleted} {
			if err := d.Send(ctx, accounts.Message{Purpose: purpose, Token: "fixture", ExpiresAt: time.Unix(0, 0)}); err != nil {
				t.Fatal(err)
			}
		}
		msg := inbox.Messages()
		if !strings.HasSuffix(msg[0].Text, "https://app.example.org/account-deletion#fixture") || !strings.Contains(msg[0].Text, "1970-01-01T00:00:00Z") || strings.Contains(msg[0].Text, "sign-in methods") != english {
			t.Error("wrong confirmation mail")
		}
		if !strings.Contains(msg[1].Text, "Konto gelöscht") || !strings.Contains(msg[1].Text, "deleted your account") || strings.Contains(msg[1].Text, "fixture") {
			t.Error("wrong closing notice")
		}
	}
}

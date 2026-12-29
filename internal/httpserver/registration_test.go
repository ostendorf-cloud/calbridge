// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	accounts "github.com/ostendorf-cloud/accounts-go"

	"github.com/ostendorf-cloud/calbridge/internal/account"
	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/httpserver"
)

type testInbox struct{ confirmation string }

func (in *testInbox) Send(_ context.Context, m accounts.Message) error {
	if m.Purpose == accounts.InvitationConfirmation {
		in.confirmation = m.Token
	}
	return nil
}

func TestOperatorInvitationAndProfileExport(t *testing.T) {
	in := &testInbox{}
	e := newAuthEnv(t, func(o *httpserver.Options) {
		svc, err := o.SignIn.Shared.WithMail(accounts.MailConfig{Mail: in, Submit: func(work func(context.Context)) bool { work(t.Context()); return true }})
		if err != nil {
			t.Fatal(err)
		}
		o.SignIn.Shared = svc
	})
	email := "first@example.org"
	result, err := e.service.Shared.CreateServerInvitation(t.Context(), accounts.InvitationInput{Delivery: "link", Email: &email, ExpiresAt: time.Now().UTC().Add(time.Hour), Inviter: "calbridge", Purpose: "calbridge", Payload: []byte(`{"note":"test"}`)})
	if err != nil {
		t.Fatal(err)
	}
	_, token, _ := strings.Cut(*result.Link, "#")
	if err := e.service.Shared.RequestInvitationConfirmation(t.Context(), token, "en"); err != nil || in.confirmation == "" {
		t.Fatalf("confirmation: %v", err)
	}
	body := []byte(`{"email":"first@example.org","password":"example password","invited_signup":{"token":"` + token + `","confirmation":"` + in.confirmation + `"}}`)
	registered := e.sharedWrite(t, "POST", "accounts", body, nil, nil, 201)
	session := cookieNamed(registered, httpserver.SessionCookie)
	if session == nil {
		t.Fatal("no session")
	}
	me := decode[gen.Me](t, e.req("GET", "/v1/me", nil, session))
	if _, err := e.owner(t).Exec(t.Context(), `INSERT INTO accounts_go.account_profiles(id,account_id,display_name,picture,picture_version,created_at,updated_at)
 VALUES(uuidv7(),$1,'First',decode('FFD8FFD9','hex'),uuidv7(),now(),now()) ON CONFLICT(account_id) DO UPDATE SET display_name=excluded.display_name,picture=excluded.picture,picture_version=excluded.picture_version`, me.Id); err != nil {
		t.Fatal(err)
	}
	download := e.req("GET", "/v1/me/export", nil, session)
	got := decode[account.Export](t, download)
	if got.Version != 4 || got.Account.ID != me.Id || got.Account.DisplayName != "First" || got.Account.PictureMediaType != "image/jpeg" || len(got.Account.Picture) != 4 || len(got.Invitations) != 1 || got.Invitations[0].Note != "test" || len(got.Organizations) != 1 || got.Organizations[0].Role != "owner" {
		t.Fatal("incomplete account export")
	}
	for _, secret := range []string{token, in.confirmation, session.Value, "example password", "password_hash"} {
		if strings.Contains(download.Body.String(), secret) {
			t.Fatal("export contains credentials")
		}
	}
	other := e.personSession(t, "second@example.org", "Second")
	proof := cookieNamed(registered, "__Host-calbridge_csrf")
	if proof == nil {
		t.Fatal("missing proof")
	}
	for i, want := range []string{"First", "first"} {
		address := []string{"second@example.org", "third@example.org"}[i]
		if i == 1 {
			if _, err := e.owner(t).Exec(t.Context(), "UPDATE accounts_go.account_profiles SET display_name=NULL WHERE account_id=$1", me.Id); err != nil {
				t.Fatal(err)
			}
		}
		r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/shares", strings.NewReader(`{"email":"`+address+`","level":"busy"}`))
		r.Host = apiHost
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", appURL)
		r.Header.Set("X-CSRF-Token", proof.Value)
		r.AddCookie(session)
		r.AddCookie(proof)
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, r)
		if rec.Code != 201 {
			t.Fatal(rec.Code)
		}
		msg := e.mail.Messages()[i]
		if !strings.HasPrefix(msg.Subject, want+" ") {
			t.Fatalf("sender %q", msg.Subject)
		}
		if i == 0 {
			link := linkToken.FindStringSubmatch(msg.Text)[1]
			accepted := e.send("POST", "/v1/shares/accept", `{"token":"`+link+`"}`, other)
			if accepted.Code != 200 || decode[gen.Share](t, accepted).OtherName != "first" {
				t.Fatal("missing organization name")
			}
		}
	}
	if user := decode[account.Export](t, e.req("GET", "/v1/me/export", nil, other)); user.Account.Picture != nil || user.Account.ID == me.Id {
		t.Fatal("profile crossed accounts")
	}
}

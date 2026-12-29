// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/httpserver"
	"github.com/ostendorf-cloud/calbridge/internal/signin/google"
)

var linkToken = regexp.MustCompile(`/shares/accept#([A-Za-z0-9_-]{43})`)

// send sends a request with a JSON body, the Origin of the app and the session.
func (e *authEnv) send(method, target, body string, session *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(context.Background(), method, target, strings.NewReader(body))
	r.Host, r.RemoteAddr = apiHost, "192.0.2.10:4444"
	r.Header.Set("Origin", appURL)
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if session != nil {
		r.AddCookie(session)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	return rec
}

// person signs in a new person through an invitation and returns the session.
func (e *authEnv) person(t *testing.T, subject, email, name string) *http.Cookie {
	t.Helper()
	e.google.mu.Lock()
	e.google.claims = google.Claims{Subject: subject, Email: email, Name: name, Locale: "en"}
	e.google.mu.Unlock()
	return e.signIn(t, e.invite(t, email))
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", rec.Body, err)
	}
	return v
}

func TestUpdateMe(t *testing.T) {
	t.Parallel()
	e := newAuthEnv(t)
	session := e.person(t, "sub-anna", "anna@example.org", "Anna Muster")

	rec := e.send(http.MethodPatch, "/v1/me", `{"display_name":"  Anna M.  ","locale":"de"}`, session)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch: %d %s", rec.Code, rec.Body)
	}
	me := decode[gen.Me](t, rec)
	if me.DisplayName != "Anna M." || me.Locale != "de" {
		t.Errorf("me = %+v", me)
	}
	if got := decode[gen.Me](t, e.send(http.MethodGet, "/v1/me", "", session)); got.DisplayName != "Anna M." || got.Locale != "de" {
		t.Errorf("the change is not kept: %+v", got)
	}
	// A field left out stays.
	if got := decode[gen.Me](t, e.send(http.MethodPatch, "/v1/me", `{"locale":"en"}`, session)); got.DisplayName != "Anna M." || got.Locale != "en" {
		t.Errorf("a field left out changed: %+v", got)
	}

	for name, body := range map[string]string{
		"empty name":   `{"display_name":"   "}`,
		"long name":    `{"display_name":"` + strings.Repeat("a", 101) + `"}`,
		"other locale": `{"locale":"fr"}`,
		"other field":  `{"state":"disabled"}`,
	} {
		if rec := e.send(http.MethodPatch, "/v1/me", body, session); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", name, rec.Code)
		}
	}
}

func TestSharesOverHTTP(t *testing.T) {
	t.Parallel()
	e := newAuthEnv(t)
	anna := e.person(t, "sub-anna", "anna@example.org", "Anna Muster")
	ben := e.person(t, "sub-ben", "ben@example.org", "Ben Beispiel")
	carl := e.person(t, "sub-carl", "carl@example.org", "Carl Dritter")

	rec := e.send(http.MethodPost, "/v1/shares", `{"email":"Ben@Example.org","level":"busy"}`, anna)
	if rec.Code != http.StatusCreated {
		t.Fatalf("offer: %d %s", rec.Code, rec.Body)
	}
	offered := decode[gen.Share](t, rec)
	if offered.Side != gen.Offered || offered.State != gen.ShareStateProposed || offered.Level != gen.ShareLevelBusy ||
		offered.ToEmail == nil || *offered.ToEmail != "ben@example.org" {
		t.Errorf("offered = %+v", offered)
	}
	msgs := e.mail.Messages()
	if len(msgs) != 1 {
		t.Fatalf("%d mails, want 1", len(msgs))
	}
	token := linkToken.FindStringSubmatch(msgs[0].Text)[1]

	// The other side cannot see or change an open offer. It is not found.
	id := offered.Id.String()
	if rec := e.send(http.MethodPatch, "/v1/shares/"+id, `{"level":"details"}`, carl); rec.Code != http.StatusNotFound {
		t.Errorf("a stranger changes the level: %d", rec.Code)
	}
	if rec := e.send(http.MethodPost, "/v1/shares/"+id+"/end", "", carl); rec.Code != http.StatusNotFound {
		t.Errorf("a stranger ends the share: %d", rec.Code)
	}
	if got := decode[gen.SharePage](t, e.send(http.MethodGet, "/v1/shares", "", carl)); len(got.Items) != 0 {
		t.Errorf("a stranger sees %+v", got.Items)
	}

	// Ben accepts. An unknown token and the used one answer alike.
	rec = e.send(http.MethodPost, "/v1/shares/accept", `{"token":"`+token+`"}`, ben)
	if rec.Code != http.StatusOK {
		t.Fatalf("accept: %d %s", rec.Code, rec.Body)
	}
	accepted := decode[gen.Share](t, rec)
	if accepted.Side != gen.Received || accepted.State != gen.ShareStateAccepted || accepted.OtherName != "Anna Muster" || accepted.ToEmail != nil {
		t.Errorf("accepted = %+v", accepted)
	}
	var first gen.Problem
	for i, tok := range []string{token, strings.Repeat("A", 43)} {
		rec := e.send(http.MethodPost, "/v1/shares/accept", `{"token":"`+tok+`"}`, carl)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("accept %d: %d %s", i, rec.Code, rec.Body)
		}
		p := decode[gen.Problem](t, rec)
		if p.Code != gen.ErrorCodeShareTokenInvalid {
			t.Errorf("code = %q", p.Code)
		}
		if i == 0 {
			first = p
		} else if p.Title != first.Title || p.Status != first.Status {
			t.Errorf("an unknown and a used token answer differently: %+v and %+v", first, p)
		}
	}

	hide := "/v1/shares/" + id + "/hide"
	const all = "/v1/shares/hide-ended"
	for _, path := range []string{hide, all} {
		if r := e.send(http.MethodPost, path, "", nil); r.Code != http.StatusUnauthorized {
			t.Errorf("anonymous: %d", r.Code)
		}
	}
	if r := e.send(http.MethodPost, hide, "", carl); r.Code != http.StatusNotFound {
		t.Errorf("stranger: %d", r.Code)
	}
	if r := e.send(http.MethodPost, hide, "", anna); r.Code != http.StatusConflict || decode[gen.Problem](t, r).Code != "invalid_state" {
		t.Errorf("open: %d", r.Code)
	}
	// The receiving side does not change the level. The offering side does, and ends.
	if rec := e.send(http.MethodPatch, "/v1/shares/"+id, `{"level":"details"}`, ben); rec.Code != http.StatusNotFound {
		t.Errorf("the receiving side changes the level: %d", rec.Code)
	}
	rec = e.send(http.MethodPatch, "/v1/shares/"+id, `{"level":"title"}`, anna)
	if rec.Code != http.StatusOK || decode[gen.Share](t, rec).Level != gen.ShareLevelTitle {
		t.Errorf("change the level: %d %s", rec.Code, rec.Body)
	}
	for range 2 { // Repeating it succeeds.
		if rec := e.send(http.MethodPost, "/v1/shares/"+id+"/end", "", ben); rec.Code != http.StatusNoContent {
			t.Errorf("end: %d %s", rec.Code, rec.Body)
		}
	}
	list := decode[gen.SharePage](t, e.send(http.MethodGet, "/v1/shares", "", anna))
	if len(list.Items) != 1 || list.Items[0].State != gen.ShareStateEnded || list.Items[0].EndedAt == nil {
		t.Errorf("list = %+v", list.Items)
	}
	if rec := e.send(http.MethodPatch, "/v1/shares/"+id, `{"level":"busy"}`, anna); rec.Code != http.StatusConflict {
		t.Errorf("change an ended share: %d", rec.Code)
	}
	for _, session := range []*http.Cookie{anna, ben} {
		for _, path := range []string{hide, hide, all} {
			if r := e.send(http.MethodPost, path, "", session); r.Code != http.StatusNoContent {
				t.Errorf("hide: %d %s", r.Code, r.Body)
			}
		}
	}
}

func TestShareValidationAndLimit(t *testing.T) {
	t.Parallel()
	e := newAuthEnv(t)
	anna := e.person(t, "sub-anna", "anna@example.org", "Anna Muster")

	for name, body := range map[string]string{
		"no address":    `{"level":"busy"}`,
		"bad level":     `{"email":"ben@example.org","level":"everything"}`,
		"not an e-mail": `{"email":"not-an-address","level":"busy"}`,
		"extra field":   `{"email":"ben@example.org","level":"busy","state":"accepted"}`,
	} {
		if rec := e.send(http.MethodPost, "/v1/shares", body, anna); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", name, rec.Code)
		}
	}
	// The limit of open offers is 2 in this environment.
	for _, to := range []string{"b1@example.org", "b2@example.org"} {
		if rec := e.send(http.MethodPost, "/v1/shares", `{"email":"`+to+`","level":"busy"}`, anna); rec.Code != http.StatusCreated {
			t.Fatalf("offer to %s: %d %s", to, rec.Code, rec.Body)
		}
	}
	rec := e.send(http.MethodPost, "/v1/shares", `{"email":"b3@example.org","level":"busy"}`, anna)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("over the limit: %d %s", rec.Code, rec.Body)
	}
	if p := decode[gen.Problem](t, rec); p.Code != gen.ErrorCodeShareLimitReached || p.Limit == nil || *p.Limit != gen.ShareLimitOpenOffers {
		t.Errorf("problem = %+v", p)
	}
	if rec := e.send(http.MethodPost, "/v1/shares/accept", `{"token":"has space"}`, anna); rec.Code != http.StatusBadRequest {
		t.Errorf("a malformed token: %d", rec.Code)
	}
	if rec := e.send(http.MethodGet, "/v1/shares?cursor=not-a-cursor", "", anna); rec.Code != http.StatusBadRequest {
		t.Errorf("a malformed cursor: %d", rec.Code)
	}
}

func TestSharesPageWithACursor(t *testing.T) {
	t.Parallel()
	e := newAuthEnv(t)
	anna := e.person(t, "sub-anna", "anna@example.org", "Anna Muster")
	ids := map[string]bool{}
	for _, to := range []string{"b1@example.org", "b2@example.org", "b3@example.org"} {
		rec := e.send(http.MethodPost, "/v1/shares", `{"email":"`+to+`","level":"busy"}`, anna)
		if rec.Code == http.StatusCreated {
			ids[decode[gen.Share](t, rec).Id.String()] = true
		} else {
			// Two offers are open at most. End the oldest to make room.
			list := decode[gen.SharePage](t, e.send(http.MethodGet, "/v1/shares", "", anna))
			e.send(http.MethodPost, "/v1/shares/"+list.Items[len(list.Items)-1].Id.String()+"/end", "", anna)
			rec = e.send(http.MethodPost, "/v1/shares", `{"email":"`+to+`","level":"busy"}`, anna)
			ids[decode[gen.Share](t, rec).Id.String()] = true
		}
		*e.now = e.now.Add(time.Minute)
	}
	seen := map[string]bool{}
	cursor := ""
	for range 5 {
		target := "/v1/shares?limit=2"
		if cursor != "" {
			target += "&cursor=" + url.QueryEscape(cursor)
		}
		page := decode[gen.SharePage](t, e.send(http.MethodGet, target, "", anna))
		for _, s := range page.Items {
			if seen[s.Id.String()] {
				t.Fatalf("share %s listed twice", s.Id)
			}
			seen[s.Id.String()] = true
		}
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}
	if len(seen) != 3 {
		t.Errorf("the pages hold %d shares, want 3", len(seen))
	}
}

func TestAcceptSharesTheRateLimitOfTheSignIn(t *testing.T) {
	t.Parallel()
	e := newAuthEnv(t)
	anna := e.person(t, "sub-anna", "anna@example.org", "Anna Muster")
	// The three sign-ins of person() used three of the requests of this address.
	var last int
	for range httpserver.DefaultAuthRateLimit {
		last = e.send(http.MethodPost, "/v1/shares/accept", `{"token":"`+strings.Repeat("A", 43)+`"}`, anna).Code
		if last == http.StatusTooManyRequests {
			break
		}
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("the limit never answered 429, the last status was %d", last)
	}
}

func TestAuditEntriesOverHTTP(t *testing.T) {
	t.Parallel()
	e := newAuthEnv(t)
	anna := e.person(t, "sub-anna", "anna@example.org", "Anna Muster")
	ben := e.person(t, "sub-ben", "ben@example.org", "Ben Beispiel")

	if rec := e.send(http.MethodGet, "/v1/audit-entries", "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("without a session: %d", rec.Code)
	}

	step := func() { *e.now = e.now.Add(time.Minute) }
	step()
	rec := e.send(http.MethodPost, "/v1/shares", `{"email":"ben@example.org","level":"busy"}`, anna)
	if rec.Code != http.StatusCreated {
		t.Fatalf("offer: %d %s", rec.Code, rec.Body)
	}
	id := decode[gen.Share](t, rec).Id.String()
	token := linkToken.FindStringSubmatch(e.mail.Messages()[0].Text)[1]
	step()
	if rec := e.send(http.MethodPost, "/v1/shares/accept", `{"token":"`+token+`"}`, ben); rec.Code != http.StatusOK {
		t.Fatalf("accept: %d %s", rec.Code, rec.Body)
	}
	step()
	if rec := e.send(http.MethodPost, "/v1/shares/"+id+"/end", "", anna); rec.Code != http.StatusNoContent {
		t.Fatalf("end: %d %s", rec.Code, rec.Body)
	}

	rec = e.send(http.MethodGet, "/v1/audit-entries", "", anna)
	if rec.Code != http.StatusOK {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	got := decode[gen.AuditEntryPage](t, rec)
	if got.NextCursor != nil {
		t.Errorf("next_cursor = %q on the only page", *got.NextCursor)
	}
	var actions []string
	for _, it := range got.Items {
		if strings.HasPrefix(it.Action, "share.") {
			actions = append(actions, it.Action)
		}
	}
	want := []string{"share.ended", "share.accepted", "share.offered"}
	if strings.Join(actions, ",") != strings.Join(want, ",") {
		t.Fatalf("Anna's share actions = %v, want %v", actions, want)
	}
	for i, it := range got.Items[:3] {
		byYou := it.Action != "share.accepted"
		if it.ByYou != byYou {
			t.Errorf("entry %d (%s): by_you = %v, want %v", i, it.Action, it.ByYou, byYou)
		}
		if it.SubjectType != "share" || it.SubjectId.String() != id {
			t.Errorf("entry %d: subject = %s %s", i, it.SubjectType, it.SubjectId)
		}
	}
	if got.Items[0].OtherName != "Ben Beispiel" || got.Items[1].OtherName != "Ben Beispiel" {
		t.Errorf("other_name = %q, %q, want Ben Beispiel", got.Items[0].OtherName, got.Items[1].OtherName)
	}

	// Ben sees his own rows only: the accept, the end, and no offer.
	var bens []string
	for _, it := range decode[gen.AuditEntryPage](t, e.send(http.MethodGet, "/v1/audit-entries", "", ben)).Items {
		if strings.HasPrefix(it.Action, "share.") {
			bens = append(bens, it.Action)
			if it.Action == "share.accepted" && !it.ByYou {
				t.Errorf("Ben's accept is not by_you")
			}
			if it.Action != "share.accepted" && it.ByYou {
				t.Errorf("%s is by_you for Ben", it.Action)
			}
		}
	}
	if strings.Contains(strings.Join(bens, ","), "share.offered") {
		t.Errorf("Ben sees the offer of Anna: %v", bens)
	}
	if len(bens) == 0 {
		t.Errorf("Ben sees no share entry")
	}
}

func TestAuditEntriesPageWithACursor(t *testing.T) {
	t.Parallel()
	e := newAuthEnv(t)
	anna := e.person(t, "sub-anna", "anna@example.org", "Anna Muster")
	*e.now = e.now.Add(time.Minute)
	if rec := e.send(http.MethodPost, "/v1/shares", `{"email":"ben@example.org","level":"busy"}`, anna); rec.Code != http.StatusCreated {
		t.Fatalf("offer: %d %s", rec.Code, rec.Body)
	}
	all := decode[gen.AuditEntryPage](t, e.send(http.MethodGet, "/v1/audit-entries", "", anna))
	if len(all.Items) < 2 {
		t.Fatalf("%d entries, want at least 2", len(all.Items))
	}

	var seen []string
	cursor := ""
	for i := range len(all.Items) + 1 {
		target := "/v1/audit-entries?limit=1"
		if cursor != "" {
			target += "&cursor=" + url.QueryEscape(cursor)
		}
		page := decode[gen.AuditEntryPage](t, e.send(http.MethodGet, target, "", anna))
		if len(page.Items) != 1 {
			t.Fatalf("page %d holds %d entries, want 1", i, len(page.Items))
		}
		seen = append(seen, page.Items[0].Id.String())
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}
	if len(seen) != len(all.Items) {
		t.Fatalf("the pages hold %d entries, want %d", len(seen), len(all.Items))
	}
	for i, it := range all.Items {
		if seen[i] != it.Id.String() {
			t.Errorf("entry %d = %s, want %s", i, seen[i], it.Id)
		}
	}

	rec := e.send(http.MethodGet, "/v1/audit-entries?cursor=%21%21", "", anna)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("a broken cursor: %d %s", rec.Code, rec.Body)
	}
	if p := decode[gen.Problem](t, rec); p.Errors == nil || len(*p.Errors) != 1 || (*p.Errors)[0].Field != "cursor" {
		t.Errorf("problem = %+v", p)
	}
}

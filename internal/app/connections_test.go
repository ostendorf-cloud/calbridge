// SPDX-License-Identifier: Elastic-2.0

package app_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/app"
	"github.com/ostendorf-cloud/calbridge/internal/config"

	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
	"github.com/ostendorf-cloud/calbridge/internal/mail/mailtest"
	"github.com/ostendorf-cloud/calbridge/internal/microsoftstub"
	"github.com/ostendorf-cloud/calbridge/internal/share"
)

const (
	testAPI     = "http://api.test"
	testAppHost = "app.test"
	testWebApp  = "https://" + testAppHost

	// The account of the target in the test from start to end.
	work = "anna@work.example"
)

// world is the server with its worker against a real database and the Microsoft stub. Nothing
// runs in the background: a test calls each tick.
type world struct {
	pool         *pgxpool.Pool
	ownerURL     string
	account, org uuid.UUID
	t            *testing.T
	app          *app.App
	stub         *microsoftstub.Stub
	stubURL      string
	session      *http.Cookie
}

func newWorld(t *testing.T) *world {
	t.Helper()
	url := dbtest.NewMigrated(t)
	pool, err := pgxpool.New(t.Context(), dbtest.APIURL(url))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	server := httptest.NewUnstartedServer(nil)
	stubURL := "http://" + server.Listener.Addr().String()
	stub := microsoftstub.New(stubURL+"/v1.0", "stub-id", "stub-secret", []string{testAPI + "/v1/connect/microsoft/callback"})
	server.Config.Handler = stub.Handler()
	server.Start()
	t.Cleanup(server.Close)

	built, err := app.New(t.Context(), app.Options{
		Pool: pool, Policy: pool,
		Logger: slog.New(slog.DiscardHandler),
		Config: config.Config{
			AppURL: testWebApp, APIURL: testAPI,
			AllowedOrigins: []string{testWebApp}, AllowedHosts: []string{"api.test", testAppHost},
			Microsoft: config.Microsoft{
				ClientID: "stub-id", ClientSecret: "stub-secret", Tenant: "common",
				AuthURL: stubURL + "/common/oauth2/v2.0/authorize", LoginURL: stubURL, GraphURL: stubURL + "/v1.0",
			},
			Encryption: keys(), SyncInterval: time.Minute, SyncRatePerGrant: 1000, SyncBurstPerGrant: 1000,
			AuthRateLimit: 1000, ConnectionMaxPerOrganization: 20, Share: config.ShareLimits{MaxAccepted: 20},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	w := &world{pool: pool, ownerURL: url, t: t, app: built, stub: stub, stubURL: stubURL}
	w.session = w.signUp(pool, url)
	return w
}

// signUp makes a person with their own organization and opens a session.
func (w *world) signUp(pool *pgxpool.Pool, ownerURL string) *http.Cookie {
	w.t.Helper()
	ctx := w.t.Context()
	owner, err := pgx.Connect(ctx, ownerURL)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = owner.Close(ctx) }()
	account, org := uuid.New(), uuid.New()
	w.account, w.org = account, org
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO accounts (id, display_name, state, created_at, updated_at) VALUES ($1, 'Anna', 'active', now(), now())`, []any{account}},
		{`INSERT INTO organizations (id, name, kind, owner_account_id, created_at, updated_at) VALUES ($1, 'Anna', 'personal', $2, now(), now())`, []any{org, account}},
		{`INSERT INTO organization_members (organization_id, account_id, role, created_at) VALUES ($1, $2, 'owner', now())`, []any{org, account}},
	} {
		if _, err := owner.Exec(ctx, q.sql, q.args...); err != nil {
			w.t.Fatal(err)
		}
	}
	return dbtest.Session(w.t, pool, account, account.String()+"@example.org")
}

// api sends a request of the signed-in person and checks the status.
func (w *world) api(method, target, body string, want int, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	w.t.Helper()
	r := httptest.NewRequestWithContext(w.t.Context(), method, target, strings.NewReader(body))
	r.Host = testAppHost
	r.RemoteAddr = "192.0.2.10:4444"
	r.Header.Set("Origin", testWebApp)
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	dbtest.AddSession(r, w.session)
	for _, c := range cookies {
		r.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	w.app.Handler.ServeHTTP(rec, r)
	if rec.Code != want {
		w.t.Fatalf("%s %s = %d, want %d: %s", method, r.URL.Path, rec.Code, want, rec.Body)
	}
	return rec
}

// connect adds the Microsoft account of email through the stub and returns the IDs of its
// calendars by name.
func (w *world) connect(email string) map[string]string {
	w.t.Helper()
	before := w.calendars()
	start := w.api(http.MethodGet, "/v1/connect/microsoft/start", "", http.StatusFound)
	authorize, err := url.Parse(start.Header().Get("Location"))
	if err != nil {
		w.t.Fatal(err)
	}
	form := authorize.Query()
	form.Set("email", email)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(w.t.Context(), http.MethodPost, w.stubURL+"/common/oauth2/v2.0/authorize", strings.NewReader(form.Encode()))
	if err != nil {
		w.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	_ = resp.Body.Close()
	back, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		w.t.Fatal(err)
	}
	// The API forwards the callback without access to the app's host-only cookies.
	reqBack := httptest.NewRequestWithContext(w.t.Context(), http.MethodGet, back.RequestURI(), nil)
	reqBack.Host = back.Host
	forward := httptest.NewRecorder()
	w.app.Handler.ServeHTTP(forward, reqBack)
	if forward.Code != http.StatusSeeOther || forward.Header().Get("Location") != testWebApp+back.RequestURI() {
		w.t.Fatalf("callback did not redirect to the app with its query (status %d)", forward.Code)
	}
	w.api(http.MethodGet, back.RequestURI(), "", http.StatusFound, start.Result().Cookies()...)

	added := map[string]string{}
	for id, name := range w.calendars() {
		if _, ok := before[id]; !ok {
			added[name] = id
		}
	}
	if len(added) < 2 {
		w.t.Fatalf("calendars of %s = %v", email, added)
	}
	return added
}

// calendars are the names of all connected calendars by ID.
func (w *world) calendars() map[string]string {
	w.t.Helper()
	var list struct {
		Items []struct {
			Calendars []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"calendars"`
		} `json:"items"`
	}
	w.decode(w.api(http.MethodGet, "/v1/grants", "", http.StatusOK), &list)
	out := map[string]string{}
	for _, g := range list.Items {
		for _, c := range g.Calendars {
			out[c.ID] = c.Name
		}
	}
	return out
}

func (w *world) decode(rec *httptest.ResponseRecorder, v any) {
	w.t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		w.t.Fatal(err)
	}
}

// create makes a connection and returns its path.
func (w *world) create(source, target, level string) string {
	w.t.Helper()
	var made struct {
		ID string `json:"id"`
	}
	w.decode(w.api(http.MethodPost, "/v1/connections",
		`{"source_calendar_id":"`+source+`","target_calendar_id":"`+target+`","level":"`+level+`"}`,
		http.StatusCreated), &made)
	return "/v1/connections/" + made.ID
}

func (w *world) tick() {
	w.t.Helper()
	w.app.Worker.Tick(w.t.Context())
}

func (w *world) control(method, email, calendar, path, body string, want int) []byte {
	w.t.Helper()
	req, err := http.NewRequestWithContext(w.t.Context(), method,
		w.stubURL+"/stub/"+url.PathEscape(email)+"/calendars/"+calendar+"/events"+path, strings.NewReader(body))
	if err != nil {
		w.t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	out, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != want {
		w.t.Fatalf("%s %s %s = %d %s %v", method, email, calendar, resp.StatusCode, out, err)
	}
	return out
}

// put adds or replaces an event of one hour, days from now.
func (w *world) put(email, calendar, id, subject string, days int) {
	w.t.Helper()
	start := time.Now().UTC().Truncate(time.Hour).Add(time.Duration(days) * 24 * time.Hour)
	body, err := json.Marshal(microsoftstub.Event{ID: id, Subject: subject, Start: start, End: start.Add(time.Hour)})
	if err != nil {
		w.t.Fatal(err)
	}
	w.control(http.MethodPost, email, calendar, "", string(body), http.StatusCreated)
}

func (w *world) events(email, calendar string) []microsoftstub.Event {
	w.t.Helper()
	var list struct {
		Value []microsoftstub.Event `json:"value"`
	}
	if err := json.Unmarshal(w.control(http.MethodGet, email, calendar, "", "", http.StatusOK), &list); err != nil {
		w.t.Fatal(err)
	}
	return list.Value
}

// wantWork compares the subjects of the calendar of work, the target.
func (w *world) wantWork(step string, want ...string) {
	w.t.Helper()
	got := []string{}
	for _, e := range w.events(work, "calendar") {
		got = append(got, e.Subject)
	}
	slices.Sort(got)
	slices.Sort(want)
	if diff := cmp.Diff(append([]string{}, want...), got); diff != "" {
		w.t.Fatalf("%s: events of the target (-want +got):\n%s", step, diff)
	}
}

func TestAConnectionFromStartToEnd(t *testing.T) {
	t.Parallel()

	const anna = "anna@example.org"
	w := newWorld(t)
	source, target := w.connect(anna)["Calendar"], w.connect(work)["Calendar"]
	w.put(anna, "calendar", "e1", "Dentist", 1)
	w.put(work, "calendar", "own", "Standup", 1)

	path := w.create(source, target, "title")
	w.tick()
	w.wantWork("create", "Standup", "Dentist")

	w.put(anna, "calendar", "e1", "Doctor", 2)
	w.tick()
	w.wantWork("change at the source", "Standup", "Doctor")

	w.control(http.MethodDelete, anna, "calendar", "/e1", "", http.StatusNoContent)
	w.tick()
	w.wantWork("delete at the source", "Standup")

	w.api(http.MethodPost, path+"/pause", "", http.StatusOK)
	w.put(anna, "calendar", "e2", "Lunch", 3)
	w.put(anna, "calendar", "e3", "Sport", 4)
	w.tick()
	w.wantWork("paused", "Standup")

	w.api(http.MethodPost, path+"/resume", "", http.StatusOK)
	w.tick()
	w.wantWork("resume", "Standup", "Lunch", "Sport")

	w.api(http.MethodPatch, path, `{"rules":[{"match":{"title_word":"lunch"},"action":"skip"}]}`, http.StatusOK)
	w.tick()
	w.wantWork("skip rule", "Standup", "Sport")

	w.api(http.MethodDelete, path+"?copies=remove", "", http.StatusAccepted)
	w.tick()
	w.wantWork("remove", "Standup")
	w.api(http.MethodGet, path, "", http.StatusNotFound)

	// The copies are busy blocks this time, and they stay.
	path = w.create(source, target, "busy")
	w.tick()
	w.wantWork("busy", "Standup", "Busy", "Busy")
	w.api(http.MethodDelete, path+"?copies=keep", "", http.StatusAccepted)
	w.tick()
	w.wantWork("keep", "Standup", "Busy", "Busy")
	w.api(http.MethodGet, path, "", http.StatusNotFound)
}

// A to B, B to C and C to A over two accounts: a copy is never a source, so nothing goes round.
func TestACircleOfConnections(t *testing.T) {
	t.Parallel()

	const anna = "anna@example.org"
	w := newWorld(t)
	w.stub.AddCalendar(work, "family")
	a := w.connect(anna)["Calendar"]
	at := w.connect(work)
	places := [][2]string{{anna, "calendar"}, {work, "calendar"}, {work, "family"}}
	for i, p := range places {
		w.put(p[0], p[1], "own", "Own "+p[1]+" of "+p[0], i+1)
	}
	own := make([]microsoftstub.Event, len(places))
	for i, p := range places {
		own[i] = w.events(p[0], p[1])[0]
	}
	w.create(a, at["Calendar"], "title")
	w.create(at["Calendar"], at["family"], "title")
	w.create(at["family"], a, "title")
	count := func() (n []int) {
		for _, p := range places {
			n = append(n, len(w.events(p[0], p[1])))
		}
		return n
	}

	w.tick()
	w.tick()
	second := count()
	w.tick()

	if diff := cmp.Diff([]int{2, 2, 2}, second); diff != "" {
		t.Errorf("events after two ticks (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(second, count()); diff != "" {
		t.Errorf("events after three ticks (-second +third):\n%s", diff)
	}
	for i, p := range places {
		if !slices.ContainsFunc(w.events(p[0], p[1]), func(e microsoftstub.Event) bool { return cmp.Equal(e, own[i]) }) {
			t.Errorf("the own event of %s %s changed or is gone: %+v", p[0], p[1], w.events(p[0], p[1]))
		}
	}
}

func TestSharedPassThroughAPI(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	const sender = "sender@example.org"
	a := w.session
	source := w.connect(sender)["Calendar"]
	w.put(sender, "calendar", "e1", "Meeting", 1)
	owner, err := pgx.Connect(ctx, w.ownerURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	if _, err := owner.Exec(ctx, `UPDATE calendars SET tracked = true WHERE id = $1`, source); err != nil {
		t.Fatal(err)
	}
	mail := &mailtest.Recorder{}
	svc := share.Service{Pool: w.pool, Mail: mail, AppURL: testWebApp, Limits: config.ShareLimits{MaxAccepted: 20, MaxOpenOffers: 5, MaxOffersPerDay: 5, OfferTTL: time.Hour}}
	offer, err := svc.Offer(ctx, w.account, w.org, "receiver@example.org", share.LevelTitle)
	if err != nil {
		t.Fatal(err)
	}
	link := regexp.MustCompile(`/shares/accept#([A-Za-z0-9_-]{43})`).FindStringSubmatch(mail.Messages()[0].Text)
	if len(link) != 2 {
		t.Fatal("missing acceptance link")
	}
	b := w.signUp(w.pool, w.ownerURL)
	w.session = b
	w.api(http.MethodPost, "/v1/shares/accept", `{"token":"`+link[1]+`"}`, http.StatusOK)
	target := w.connect(work)["Calendar"]
	path := "/v1/shares/" + offer.ID.String()
	w.session = a
	w.api(http.MethodPatch, path, `{"source_calendar_id":"`+source+`"}`, http.StatusOK)
	w.session = b
	body := `{"share_id":"` + offer.ID.String() + `","target_calendar_id":"` + target + `"}`
	w.api(http.MethodPost, "/v1/connections", strings.TrimSuffix(body, "}")+`,"level":"details"}`, http.StatusBadRequest)
	rec := w.api(http.MethodPost, "/v1/connections", body, http.StatusCreated)
	var made struct {
		ID string `json:"id"`
	}
	w.decode(rec, &made)
	for _, r := range []*httptest.ResponseRecorder{rec, w.api(http.MethodGet, "/v1/shares", "", 200), w.api(http.MethodGet, "/v1/connections", "", 200)} {
		if strings.Contains(r.Body.String(), source) || strings.Contains(r.Body.String(), sender) {
			t.Fatal("foreign source in response")
		}
	}
	w.tick()
	w.wantWork("shared title", "Meeting")
	w.session = w.signUp(w.pool, w.ownerURL)
	w.api(http.MethodGet, "/v1/connections/"+made.ID, "", http.StatusNotFound)
	w.session = a
	w.api(http.MethodPatch, path, `{"level":"busy"}`, 200)
	w.tick()
	w.wantWork("downgrade", "Busy")
	w.session = b
	w.api(http.MethodDelete, "/v1/connections/"+made.ID+"?copies=remove", "", http.StatusAccepted)
	w.tick()
	w.wantWork("cleanup")
	w.api(http.MethodGet, "/v1/connections/"+made.ID, "", http.StatusNotFound)
}

// SPDX-License-Identifier: Elastic-2.0

package share_test

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/share"
)

// snapshot is the state of every share and audit row, to see that a call changed nothing.
func snapshot(t *testing.T, e *env) string {
	t.Helper()
	var shares, audit string
	if err := e.Owner.QueryRow(t.Context(),
		`SELECT COALESCE(string_agg(s::text, E'\n' ORDER BY id), '') FROM shares s`).Scan(&shares); err != nil {
		t.Fatal(err)
	}
	if err := e.Owner.QueryRow(t.Context(),
		`SELECT COALESCE(string_agg(a::text, E'\n' ORDER BY id), '') FROM audit_events a`).Scan(&audit); err != nil {
		t.Fatal(err)
	}
	return shares + "\n--\n" + audit
}

// TestAStrangerReachesNothing has three accounts. A offers to B. C calls every method with the
// share ID and with the organization IDs of A and B. Nothing is returned and nothing changes.
func TestAStrangerReachesNothing(t *testing.T) {
	e := newEnv(t, defaultLimits)
	a := e.person(t, "Anna", "en")
	b := e.person(t, "Ben", "en")
	c := e.person(t, "Cleo", "en")
	s := e.shared(t, a, b, share.LevelBusy)
	// A second offer that nobody has accepted: a stranger must not reach it either.
	open, _ := e.offer(t, a, "ben@example.org", share.LevelTitle)
	e.Time.Advance(time.Minute)
	before := snapshot(t, e)

	for _, org := range []struct {
		name string
		id   uuid.UUID
	}{{"A", a.Org}, {"B", b.Org}, {"C", c.Org}, {"unknown", uuid.New()}} {
		for _, id := range []uuid.UUID{s.ID, open.ID, uuid.New()} {
			if _, err := e.Svc.ChangeLevel(t.Context(), c.Account, org.id, id, share.LevelDetails); !errors.Is(err, share.ErrNotFound) {
				t.Errorf("ChangeLevel(%s org, %v) by C = %v, want ErrNotFound", org.name, id, err)
			}
			if err := e.Svc.Hide(t.Context(), c.Account, org.id, id); !errors.Is(err, share.ErrNotFound) {
				t.Errorf("Hide: %v", err)
			}
			if err := e.Svc.End(t.Context(), c.Account, org.id, id); !errors.Is(err, share.ErrNotFound) {
				t.Errorf("End(%s org, %v) by C = %v, want ErrNotFound", org.name, id, err)
			}
		}
		if err := e.Svc.HideAll(t.Context(), c.Account, org.id); (org.id == c.Org && err != nil) || (org.id != c.Org && !errors.Is(err, share.ErrNotFound)) {
			t.Errorf("HideAll: %v", err)
		}
		if org.id != c.Org {
			if _, err := listAll(t, e.Svc, c.Account, org.id); !errors.Is(err, share.ErrNotFound) {
				t.Errorf("List(%s org) by C = %v, want ErrNotFound", org.name, err)
			}
			if _, err := e.Svc.Audit(t.Context(), c.Account, org.id, nil, 10); !errors.Is(err, share.ErrNotFound) {
				t.Errorf("Audit(%s org) by C = %v, want ErrNotFound", org.name, err)
			}
			if _, err := e.Svc.Offer(t.Context(), c.Account, org.id, "x@example.org", share.LevelBusy); !errors.Is(err, share.ErrNotFound) {
				t.Errorf("Offer(%s org) by C = %v, want ErrNotFound", org.name, err)
			}
		}
	}
	// C's own organization with the share of A and B: not found, not forbidden.
	if _, err := e.Svc.ChangeLevel(t.Context(), c.Account, c.Org, s.ID, share.LevelDetails); errors.Is(err, share.ErrForbidden) {
		t.Error("a stranger gets ErrForbidden, which tells it the ID exists")
	}
	// C sees nothing of its own.
	if list, err := listAll(t, e.Svc, c.Account, c.Org); err != nil || len(list) != 0 {
		t.Errorf("C sees %+v, %v", list, err)
	}
	if page, err := e.Svc.Audit(t.Context(), c.Account, c.Org, nil, 10); err != nil || len(page.Entries) != 0 {
		t.Errorf("C sees the audit entries %+v, %v", page.Entries, err)
	}
	// A call by A with the organization of B, and the other way around, is not found as well.
	if _, err := listAll(t, e.Svc, a.Account, b.Org); !errors.Is(err, share.ErrNotFound) {
		t.Errorf("A lists the shares of B: %v", err)
	}
	if err := e.Svc.End(t.Context(), b.Account, a.Org, s.ID); !errors.Is(err, share.ErrNotFound) {
		t.Errorf("B ends with the organization of A: %v", err)
	}
	if after := snapshot(t, e); after != before {
		t.Errorf("a refused call changed the rows:\n%s\n---\n%s", before, after)
	}
}

func TestTheReceivingSideCannotChangeTheLevel(t *testing.T) {
	e := newEnv(t, defaultLimits)
	a := e.person(t, "Anna", "en")
	b := e.person(t, "Ben", "en")
	s := e.shared(t, a, b, share.LevelBusy)
	before := snapshot(t, e)
	if _, err := e.Svc.ChangeLevel(t.Context(), b.Account, b.Org, s.ID, share.LevelDetails); !errors.Is(err, share.ErrForbidden) {
		t.Errorf("ChangeLevel by B = %v, want ErrForbidden", err)
	}
	if after := snapshot(t, e); after != before {
		t.Error("the refused call changed rows")
	}
}

func TestEachSideReadsOnlyItsOwnAuditRows(t *testing.T) {
	e := newEnv(t, defaultLimits)
	a := e.person(t, "Anna", "en")
	b := e.person(t, "Ben", "en")
	c := e.person(t, "Cleo", "en")
	e.shared(t, a, b, share.LevelBusy)
	e.Time.Advance(time.Minute)
	e.shared(t, a, c, share.LevelTitle)

	rows := func(org uuid.UUID) int {
		return count(t, e.Owner, `SELECT count(*) FROM audit_events WHERE organization_id = $1`, org)
	}
	for _, p := range []person{a, b, c} {
		entries := e.audit(t, p)
		if len(entries) != rows(p.Org) {
			t.Errorf("%s reads %d entries, holds %d rows", p.Name, len(entries), rows(p.Org))
		}
		for _, entry := range entries {
			var org uuid.UUID
			if err := e.Owner.QueryRow(t.Context(), `SELECT organization_id FROM audit_events WHERE id = $1`, entry.ID).Scan(&org); err != nil || org != p.Org {
				t.Errorf("%s reads the row %v of organization %v", p.Name, entry.ID, org)
			}
		}
	}
	// B sees neither the offer to C nor C's name, and C does not see B's.
	for _, entry := range e.audit(t, b) {
		if entry.OtherName == "Cleo" {
			t.Error("B sees C")
		}
	}
	for _, entry := range e.audit(t, c) {
		if entry.OtherName == "Ben" {
			t.Error("C sees B")
		}
	}
	// A sees both shares in its list, B and C one each.
	for _, tt := range []struct {
		p    person
		want int
	}{{a, 2}, {b, 1}, {c, 1}} {
		list, err := listAll(t, e.Svc, tt.p.Account, tt.p.Org)
		if err != nil || len(list) != tt.want {
			t.Errorf("%s lists %d shares, want %d (%v)", tt.p.Name, len(list), tt.want, err)
		}
	}
}

func TestTheProjectionShowsWhatItShould(t *testing.T) {
	e := newEnv(t, defaultLimits)
	a := e.person(t, "Anna", "en")
	b := e.person(t, "Ben", "en")
	e.shared(t, a, b, share.LevelBusy)
	la, _ := listAll(t, e.Svc, a.Account, a.Org)
	lb, _ := listAll(t, e.Svc, b.Account, b.Org)
	if la[0].OtherName != "Ben" || la[0].ToEmail != "ben@example.org" || !la[0].OfferedByMe {
		t.Errorf("the offering side sees %+v", la[0])
	}
	if lb[0].OtherName != "Anna" || lb[0].ToEmail != "" || lb[0].OfferedByMe {
		t.Errorf("the receiving side sees %+v", lb[0])
	}
}

// An offer whose address has an account and one whose address has none give the same answer.
func TestTheAnswerIsTheSameForAKnownAndAnUnknownAddress(t *testing.T) {
	e := newEnv(t, defaultLimits)
	a := e.person(t, "Anna", "en")
	e.person(t, "Ben", "en")
	if _, err := e.Owner.Exec(t.Context(), `UPDATE accounts SET display_name = 'Ben'`); err != nil {
		t.Fatal(err)
	}
	known, errKnown := e.Svc.Offer(t.Context(), a.Account, a.Org, "ben@example.org", share.LevelBusy)
	unknown, errUnknown := e.Svc.Offer(t.Context(), a.Account, a.Org, "nobody@example.org", share.LevelBusy)
	if errKnown != nil || errUnknown != nil {
		t.Fatalf("errors: %v, %v", errKnown, errUnknown)
	}
	known.ID, unknown.ID = uuid.Nil, uuid.Nil
	known.ToEmail, unknown.ToEmail = "", ""
	if known != unknown {
		t.Errorf("the answers differ:\n%+v\n%+v", known, unknown)
	}
	msgs := e.Mail.Messages()
	if len(msgs) != 2 || msgs[0].Subject != msgs[1].Subject || len(msgs[0].Text) != len(msgs[1].Text) {
		t.Errorf("the mails differ in form: %d messages", len(msgs))
	}
}

var namesAnOrganization = regexp.MustCompile(`(?i)@organization_id|@from_organization_id|@to_organization_id`)

// TestEveryQueryNamesAnOrganization walks the query files of shares and audit events. A query
// that does not take an organization fails the test, except the two of the accept path: the one
// that reads an offer by its token and the one that accepts the row it returned.
func TestEveryQueryNamesAnOrganization(t *testing.T) {
	const lockByToken, acceptShare = "LockShareByTokenHash", "AcceptShare"
	var found int
	for _, file := range []string{"shares.sql", "audit.sql"} {
		data, err := os.ReadFile(filepath.Join("..", "db", "queries", file)) //nolint:gosec // The names are the two constants above.
		if err != nil {
			t.Fatal(err)
		}
		for _, block := range strings.Split(string(data), "-- name: ")[1:] {
			name, body, _ := strings.Cut(block, " ")
			found++
			if name == lockByToken && namesAnOrganization.MatchString(body) {
				t.Errorf("%s names an organization, so it is no longer an exception", name)
			}
			if name == lockByToken || name == acceptShare {
				continue
			}
			if !namesAnOrganization.MatchString(body) {
				t.Errorf("%s in %s has no organization parameter", name, file)
			}
		}
	}
	if found < 10 {
		t.Errorf("the walk found %d queries, so it reads the wrong files", found)
	}
}

var changesRows = regexp.MustCompile(`(?im)^\s*(UPDATE|DELETE)\b`)

// TestTheAuditTrailHasNoUpdateAndNoDelete reads the statements of audit.sql. Comments do not count.
func TestTheAuditTrailHasNoUpdateAndNoDelete(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "db", "queries", "audit.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if changesRows.Match(data) {
		t.Error("audit.sql has a statement that updates or deletes rows")
	}
}

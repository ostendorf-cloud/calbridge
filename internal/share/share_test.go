// SPDX-License-Identifier: Elastic-2.0

package share_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/share"
)

func TestHappyPath(t *testing.T) {
	e := newEnv(t, defaultLimits)
	anna := e.person(t, "Anna", "en")
	ben := e.person(t, "Ben", "de")

	offered, token := e.offer(t, anna, "Ben@Example.org", share.LevelBusy)
	if offered.State != share.StateProposed || !offered.OfferedByMe || offered.Level != share.LevelBusy {
		t.Fatalf("offered = %+v", offered)
	}
	if offered.ToEmail != "ben@example.org" {
		t.Errorf("ToEmail = %q, want it in lower case", offered.ToEmail)
	}
	if want := start.Add(14 * 24 * time.Hour); !offered.ExpiresAt.Equal(want) {
		t.Errorf("ExpiresAt = %v, want %v", offered.ExpiresAt, want)
	}

	e.Time.Advance(time.Minute)
	accepted, err := e.Svc.Accept(t.Context(), ben.Account, token)
	if err != nil {
		t.Fatalf("Accept: %v", err)
	}
	if accepted.ID != offered.ID || accepted.State != share.StateAccepted || accepted.OfferedByMe {
		t.Errorf("accepted = %+v", accepted)
	}
	if accepted.OtherName != "Anna" || accepted.ToEmail != "" {
		t.Errorf("the receiving side sees %q and the address %q, want Anna and none", accepted.OtherName, accepted.ToEmail)
	}
	if accepted.AcceptedAt == nil || !accepted.AcceptedAt.Equal(e.Time.Now()) {
		t.Errorf("AcceptedAt = %v", accepted.AcceptedAt)
	}

	e.Time.Advance(time.Minute)
	changed, err := e.Svc.ChangeLevel(t.Context(), anna.Account, anna.Org, offered.ID, share.LevelDetails)
	if err != nil {
		t.Fatalf("ChangeLevel: %v", err)
	}
	if changed.Level != share.LevelDetails || changed.State != share.StateAccepted || changed.OtherName != "Ben" {
		t.Errorf("changed = %+v", changed)
	}
	seen, err := listAll(t, e.Svc, ben.Account, ben.Org)
	if err != nil || len(seen) != 1 || seen[0].Level != share.LevelDetails {
		t.Errorf("the receiving side sees %+v, %v", seen, err)
	}

	e.Time.Advance(time.Minute)
	if err := e.Svc.End(t.Context(), ben.Account, ben.Org, offered.ID); err != nil {
		t.Fatalf("End: %v", err)
	}
	for _, p := range []person{anna, ben} {
		list, err := listAll(t, e.Svc, p.Account, p.Org)
		if err != nil || len(list) != 1 || list[0].State != share.StateEnded || list[0].EndedAt == nil {
			t.Errorf("%s sees %+v, %v", p.Name, list, err)
		}
	}

	// Both sides hold the entries of the actions they know about, in order. Ben's trail starts
	// at the accept, because the offer had no receiving side.
	want := map[string][]share.Action{
		"Anna": {share.ActionOffered, share.ActionAccepted, share.ActionLevelChanged, share.ActionEnded},
		"Ben":  {share.ActionAccepted, share.ActionLevelChanged, share.ActionEnded},
	}
	for _, p := range []person{anna, ben} {
		entries := e.audit(t, p)
		if got := actions(entries); !slices.Equal(got, want[p.Name]) {
			t.Errorf("%s: audit actions = %v, want %v", p.Name, got, want[p.Name])
		}
		for _, entry := range entries {
			if entry.SubjectType != "share" || entry.SubjectID != offered.ID {
				t.Errorf("%s: entry %+v is not about the share", p.Name, entry)
			}
		}
	}
	annaEntries := e.audit(t, anna)
	if annaEntries[len(annaEntries)-1].OtherName != "" {
		t.Errorf("the offer names an other side: %q", annaEntries[len(annaEntries)-1].OtherName)
	}
	if got := annaEntries[0].OtherName; got != "Ben" {
		t.Errorf("the end names %q, want Ben", got)
	}
	// Each side sees its own people only: Anna sees herself as actor of the offer, but not Ben
	// as the actor of the end.
	if annaEntries[0].ActorAccountID != nil {
		t.Errorf("Anna sees the account of Ben: %v", *annaEntries[0].ActorAccountID)
	}
	if got := annaEntries[3].ActorAccountID; got == nil || *got != anna.Account {
		t.Errorf("Anna's own entry has the actor %v", got)
	}
}

// A proposed offer has no receiving side yet, so the person who gets the mail cannot decline
// it by ID. They ignore it, and the offering side can withdraw it.
func TestAProposedOfferIsWithdrawnByTheOfferingSide(t *testing.T) {
	e := newEnv(t, defaultLimits)
	anna := e.person(t, "Anna", "en")
	ben := e.person(t, "Ben", "en")
	s, token := e.offer(t, anna, "ben@example.org", share.LevelTitle)

	if err := e.Svc.End(t.Context(), ben.Account, ben.Org, s.ID); !errors.Is(err, share.ErrNotFound) {
		t.Errorf("End of a proposed offer by the addressee = %v, want ErrNotFound", err)
	}
	if list, err := listAll(t, e.Svc, ben.Account, ben.Org); err != nil || len(list) != 0 {
		t.Errorf("the addressee sees %+v, %v before accepting", list, err)
	}
	e.Time.Advance(time.Minute)
	if err := e.Svc.End(t.Context(), anna.Account, anna.Org, s.ID); err != nil {
		t.Fatalf("End by the offering side: %v", err)
	}
	if _, err := e.Svc.Accept(t.Context(), ben.Account, token); !errors.Is(err, share.ErrInvalid) {
		t.Errorf("Accept of a withdrawn offer = %v, want ErrInvalid", err)
	}
}

// After the accept, the receiving side ends the share.
func TestTheReceivingSideEndsAnAcceptedShare(t *testing.T) {
	e := newEnv(t, defaultLimits)
	anna := e.person(t, "Anna", "en")
	ben := e.person(t, "Ben", "en")
	s := e.shared(t, anna, ben, share.LevelTitle)
	e.Time.Advance(time.Minute)
	if err := e.Svc.End(t.Context(), ben.Account, ben.Org, s.ID); err != nil {
		t.Fatalf("End by the receiving side: %v", err)
	}
	if got := actions(e.audit(t, ben)); !slices.Equal(got, []share.Action{share.ActionAccepted, share.ActionEnded}) {
		t.Errorf("Ben's audit = %v", got)
	}
	if got := actions(e.audit(t, anna)); !slices.Equal(got, []share.Action{share.ActionOffered, share.ActionAccepted, share.ActionEnded}) {
		t.Errorf("Anna's audit = %v", got)
	}
}

func TestEndOfAProposedOfferLeavesNoReceivingSide(t *testing.T) {
	e := newEnv(t, defaultLimits)
	anna := e.person(t, "Anna", "en")
	s, _ := e.offer(t, anna, "ben@example.org", share.LevelBusy)
	if err := e.Svc.End(t.Context(), anna.Account, anna.Org, s.ID); err != nil {
		t.Fatalf("End: %v", err)
	}
	if got := actions(e.audit(t, anna)); !slices.Equal(got, []share.Action{share.ActionOffered, share.ActionEnded}) {
		t.Errorf("audit = %v", got)
	}
	if n := count(t, e.Owner, `SELECT count(*) FROM audit_events`); n != 2 {
		t.Errorf("%d audit rows, want 2", n)
	}
}

func TestOfferExpires(t *testing.T) {
	e := newEnv(t, defaultLimits)
	anna := e.person(t, "Anna", "en")
	ben := e.person(t, "Ben", "en")
	s, token := e.offer(t, anna, "ben@example.org", share.LevelBusy)

	e.Time.Advance(14*24*time.Hour - time.Second)
	list, _ := listAll(t, e.Svc, anna.Account, anna.Org)
	if list[0].State != share.StateProposed {
		t.Errorf("a second before the end the state is %s", list[0].State)
	}
	e.Time.Advance(time.Second)
	list, _ = listAll(t, e.Svc, anna.Account, anna.Org)
	if list[0].State != share.StateExpired {
		t.Errorf("at the end the state is %s, want expired", list[0].State)
	}
	if _, err := e.Svc.Accept(t.Context(), ben.Account, token); !errors.Is(err, share.ErrInvalid) {
		t.Errorf("Accept after the end = %v, want ErrInvalid", err)
	}
	if _, err := e.Svc.ChangeLevel(t.Context(), anna.Account, anna.Org, s.ID, share.LevelDetails); !errors.Is(err, share.ErrClosed) {
		t.Errorf("ChangeLevel of an expired offer = %v, want ErrClosed", err)
	}
	if err := e.Svc.End(t.Context(), anna.Account, anna.Org, s.ID); err != nil {
		t.Errorf("End of an expired offer: %v", err)
	}
	if n := count(t, e.Owner, `SELECT count(*) FROM shares WHERE state = 'accepted'`); n != 0 {
		t.Errorf("%d accepted shares", n)
	}
}

func TestTokensThatDoNotWorkGiveOneError(t *testing.T) {
	e := newEnv(t, defaultLimits)
	anna := e.person(t, "Anna", "en")
	ben := e.person(t, "Ben", "en")
	cleo := e.person(t, "Cleo", "en")
	_, used := e.offer(t, anna, "ben@example.org", share.LevelBusy)
	if _, err := e.Svc.Accept(t.Context(), ben.Account, used); err != nil {
		t.Fatal(err)
	}
	ended, endedToken := e.offer(t, anna, "ben@example.org", share.LevelBusy)
	if err := e.Svc.End(t.Context(), anna.Account, anna.Org, ended.ID); err != nil {
		t.Fatal(err)
	}
	wrong := strings.Repeat("A", 43)

	tests := []struct{ name, token string }{
		{"empty", ""},
		{"not a token", "hello"},
		{"unknown", wrong},
		{"used", used},
		{"ended", endedToken},
	}
	for _, tt := range tests {
		_, err := e.Svc.Accept(t.Context(), cleo.Account, tt.token)
		if !errors.Is(err, share.ErrInvalid) {
			t.Errorf("%s: Accept = %v, want ErrInvalid", tt.name, err)
		}
	}
	// Ben uses the token a second time: the same error.
	if _, err := e.Svc.Accept(t.Context(), ben.Account, used); !errors.Is(err, share.ErrInvalid) {
		t.Errorf("a second Accept = %v, want ErrInvalid", err)
	}
	// An account that does not exist and one that is disabled cannot accept.
	_, fresh := e.offer(t, anna, "cleo@example.org", share.LevelBusy)
	if _, err := e.Svc.Accept(t.Context(), uuid.New(), fresh); !errors.Is(err, share.ErrInvalid) {
		t.Errorf("unknown account: Accept = %v, want ErrInvalid", err)
	}
	if _, err := e.Owner.Exec(t.Context(), `UPDATE accounts SET state = 'disabled' WHERE id = $1`, cleo.Account); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Svc.Accept(t.Context(), cleo.Account, fresh); !errors.Is(err, share.ErrInvalid) {
		t.Errorf("disabled account: Accept = %v, want ErrInvalid", err)
	}
	if n := count(t, e.Owner, `SELECT count(*) FROM shares WHERE state = 'accepted'`); n != 1 {
		t.Errorf("%d accepted shares, want 1", n)
	}
}

func TestAcceptOfAnOwnOfferIsRefused(t *testing.T) {
	e := newEnv(t, defaultLimits)
	anna := e.person(t, "Anna", "en")
	_, token := e.offer(t, anna, "anna.private@example.org", share.LevelBusy)
	if _, err := e.Svc.Accept(t.Context(), anna.Account, token); !errors.Is(err, share.ErrOwnShare) {
		t.Errorf("Accept = %v, want ErrOwnShare", err)
	}
	if n := count(t, e.Owner, `SELECT count(*) FROM shares WHERE state = 'proposed'`); n != 1 {
		t.Errorf("the offer is gone: %d proposed", n)
	}
}

func TestEndIsIdempotent(t *testing.T) {
	e := newEnv(t, defaultLimits)
	anna := e.person(t, "Anna", "en")
	ben := e.person(t, "Ben", "en")
	s := e.shared(t, anna, ben, share.LevelBusy)
	e.Time.Advance(time.Minute)
	if err := e.Svc.End(t.Context(), anna.Account, anna.Org, s.ID); err != nil {
		t.Fatal(err)
	}
	before := count(t, e.Owner, `SELECT count(*) FROM audit_events`)
	var endedAt time.Time
	if err := e.Owner.QueryRow(t.Context(), `SELECT ended_at FROM shares WHERE id = $1`, s.ID).Scan(&endedAt); err != nil {
		t.Fatal(err)
	}
	e.Time.Advance(time.Hour)
	for _, p := range []person{anna, ben, anna} {
		if err := e.Svc.End(t.Context(), p.Account, p.Org, s.ID); err != nil {
			t.Errorf("End by %s again: %v", p.Name, err)
		}
	}
	if after := count(t, e.Owner, `SELECT count(*) FROM audit_events`); after != before {
		t.Errorf("audit rows %d -> %d", before, after)
	}
	var again time.Time
	if err := e.Owner.QueryRow(t.Context(), `SELECT ended_at FROM shares WHERE id = $1`, s.ID).Scan(&again); err != nil || !again.Equal(endedAt) {
		t.Errorf("ended_at moved from %v to %v, %v", endedAt, again, err)
	}
}

func TestChangeLevelRules(t *testing.T) {
	e := newEnv(t, defaultLimits)
	anna := e.person(t, "Anna", "en")
	ben := e.person(t, "Ben", "en")
	s := e.shared(t, anna, ben, share.LevelBusy)

	if _, err := e.Svc.ChangeLevel(t.Context(), ben.Account, ben.Org, s.ID, share.LevelDetails); !errors.Is(err, share.ErrForbidden) {
		t.Errorf("ChangeLevel by the receiving side = %v, want ErrForbidden", err)
	}
	if _, err := e.Svc.ChangeLevel(t.Context(), anna.Account, anna.Org, s.ID, "all"); !errors.Is(err, share.ErrLevel) {
		t.Errorf("ChangeLevel to an unknown level = %v, want ErrLevel", err)
	}
	before := count(t, e.Owner, `SELECT count(*) FROM audit_events`)
	e.Time.Advance(time.Minute)
	if _, err := e.Svc.ChangeLevel(t.Context(), anna.Account, anna.Org, s.ID, share.LevelBusy); err != nil {
		t.Errorf("ChangeLevel to the same level: %v", err)
	}
	if after := count(t, e.Owner, `SELECT count(*) FROM audit_events`); after != before {
		t.Errorf("an unchanged level wrote %d audit rows", after-before)
	}
	if err := e.Svc.End(t.Context(), anna.Account, anna.Org, s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Svc.ChangeLevel(t.Context(), anna.Account, anna.Org, s.ID, share.LevelDetails); !errors.Is(err, share.ErrClosed) {
		t.Errorf("ChangeLevel of an ended share = %v, want ErrClosed", err)
	}
}

func TestTheOwnersCaseIsTwoShares(t *testing.T) {
	e := newEnv(t, defaultLimits)
	owner := e.person(t, "Anna", "en")
	partner := e.person(t, "Ben", "en")
	work := e.shared(t, owner, partner, share.LevelDetails)
	e.Time.Advance(time.Minute)
	private := e.shared(t, owner, partner, share.LevelBusy)
	if work.ID == private.ID {
		t.Fatal("one share")
	}
	for _, p := range []person{owner, partner} {
		list, err := listAll(t, e.Svc, p.Account, p.Org)
		if err != nil || len(list) != 2 {
			t.Fatalf("%s: List = %+v, %v", p.Name, list, err)
		}
		// The newest first.
		if list[0].ID != private.ID || list[0].Level != share.LevelBusy || list[0].State != share.StateAccepted {
			t.Errorf("%s: first = %+v", p.Name, list[0])
		}
		if list[1].ID != work.ID || list[1].Level != share.LevelDetails || list[1].State != share.StateAccepted {
			t.Errorf("%s: second = %+v", p.Name, list[1])
		}
	}
	// Ending one leaves the other.
	if err := e.Svc.End(t.Context(), partner.Account, partner.Org, work.ID); err != nil {
		t.Fatal(err)
	}
	list, _ := listAll(t, e.Svc, owner.Account, owner.Org)
	if list[0].State != share.StateAccepted || list[1].State != share.StateEnded {
		t.Errorf("states after one end: %s, %s", list[0].State, list[1].State)
	}
}

func TestAuditPages(t *testing.T) {
	e := newEnv(t, defaultLimits)
	anna := e.person(t, "Anna", "en")
	for range 5 {
		e.offer(t, anna, "ben@example.org", share.LevelBusy)
		e.Time.Advance(time.Minute)
	}
	var seen []uuid.UUID
	var cursor *share.Cursor
	for pages := 0; ; pages++ {
		if pages > 5 {
			t.Fatal("too many pages")
		}
		page, err := e.Svc.Audit(t.Context(), anna.Account, anna.Org, cursor, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range page.Entries {
			seen = append(seen, entry.ID)
		}
		if page.Next == nil {
			break
		}
		cursor = page.Next
	}
	if len(seen) != 5 {
		t.Fatalf("%d entries over the pages, want 5", len(seen))
	}
	if len(slices.Compact(slices.Clone(seen))) != 5 {
		t.Error("an entry shows twice")
	}
	// The newest first.
	var times []time.Time
	if err := e.Owner.QueryRow(t.Context(), `SELECT array_agg(at ORDER BY at DESC, id DESC) FROM audit_events`).Scan(&times); err != nil {
		t.Fatal(err)
	}
	var ids []uuid.UUID
	if err := e.Owner.QueryRow(t.Context(), `SELECT array_agg(id ORDER BY at DESC, id DESC) FROM audit_events`).Scan(&ids); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ids, seen) {
		t.Errorf("order over the pages = %v, want %v", seen, ids)
	}
}

func TestAnInactiveOrNonMemberAccountIsNotFound(t *testing.T) {
	e := newEnv(t, defaultLimits)
	anna := e.person(t, "Anna", "en")
	if _, err := e.Owner.Exec(t.Context(), `UPDATE accounts SET state = 'disabled' WHERE id = $1`, anna.Account); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Svc.Offer(t.Context(), anna.Account, anna.Org, "ben@example.org", share.LevelBusy); !errors.Is(err, share.ErrNotFound) {
		t.Errorf("Offer by a disabled account = %v, want ErrNotFound", err)
	}
	if _, err := listAll(t, e.Svc, anna.Account, anna.Org); !errors.Is(err, share.ErrNotFound) {
		t.Errorf("List by a disabled account = %v, want ErrNotFound", err)
	}
	if n := count(t, e.Owner, `SELECT count(*) FROM shares`); n != 0 {
		t.Errorf("%d shares", n)
	}
}

func TestOfferInputErrors(t *testing.T) {
	e := newEnv(t, defaultLimits)
	anna := e.person(t, "Anna", "en")
	tests := []struct {
		name  string
		email string
		level share.Level
		want  error
	}{
		{"empty address", "", share.LevelBusy, share.ErrEmail},
		{"a name in front", "Ben <ben@example.org>", share.LevelBusy, share.ErrEmail},
		{"no at", "ben.example.org", share.LevelBusy, share.ErrEmail},
		{"unknown level", "ben@example.org", "everything", share.ErrLevel},
		{"empty level", "ben@example.org", "", share.ErrLevel},
	}
	for _, tt := range tests {
		if _, err := e.Svc.Offer(t.Context(), anna.Account, anna.Org, tt.email, tt.level); !errors.Is(err, tt.want) {
			t.Errorf("%s: Offer = %v, want %v", tt.name, err, tt.want)
		}
	}
	if n := count(t, e.Owner, `SELECT count(*) FROM shares`) + len(e.Mail.Messages()); n != 0 {
		t.Errorf("an invalid offer left %d traces", n)
	}
}

func TestOnlyTheHashOfTheTokenIsStored(t *testing.T) {
	e := newEnv(t, defaultLimits)
	anna := e.person(t, "Anna", "en")
	_, token := e.offer(t, anna, "ben@example.org", share.LevelBusy)
	if n := count(t, e.Owner, `SELECT count(*) FROM shares WHERE token_hash = convert_to($1::text, 'UTF8')`, token); n != 0 {
		t.Error("the token is stored")
	}
	// Nothing of the database holds the token as text.
	var dump string
	if err := e.Owner.QueryRow(t.Context(), `SELECT string_agg(s::text, ' ') FROM shares s`).Scan(&dump); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(dump, token) {
		t.Error("the token shows in the row")
	}
	var rows int
	if err := e.Owner.QueryRow(t.Context(), `SELECT count(*) FROM audit_events a WHERE a::text LIKE '%' || $1 || '%'`, token).Scan(&rows); err != nil || rows != 0 {
		t.Errorf("the token shows in %d audit rows, %v", rows, err)
	}
}

func TestListPagesWalkEveryShareOnceNewestFirst(t *testing.T) {
	e := newEnv(t, defaultLimits)
	anna := e.person(t, "Anna", "en")
	for i := range 5 {
		e.Time.Advance(time.Minute)
		if _, err := e.Svc.Offer(t.Context(), anna.Account, anna.Org, fmt.Sprintf("p%d@example.org", i), share.LevelBusy); err != nil {
			t.Fatalf("offer %d: %v", i, err)
		}
	}
	list, err := listAll(t, e.Svc, anna.Account, anna.Org)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 5 {
		t.Fatalf("got %d shares, want 5", len(list))
	}
	seen := map[uuid.UUID]bool{}
	for i, s := range list {
		if seen[s.ID] {
			t.Fatalf("share %s listed twice", s.ID)
		}
		seen[s.ID] = true
		if i > 0 && s.CreatedAt.After(list[i-1].CreatedAt) {
			t.Fatalf("share %d is newer than the one before it", i)
		}
	}
}

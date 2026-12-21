// SPDX-License-Identifier: Elastic-2.0

package signin_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/signin"
)

// twoIdentities registers an account with a Google identity and links a Microsoft one.
func twoIdentities(t *testing.T, e *env) (uuid.UUID, []signin.Identity) {
	t.Helper()
	account := e.register(t, signin.ProviderGoogle, "g-1", "anna@example.org")
	e.clk.Advance(time.Minute)
	if err := e.svc.Link(t.Context(), signin.ProviderMicrosoft, claimsFor("m-1", "anna@work.example"), account); err != nil {
		t.Fatal(err)
	}
	page, err := e.svc.ListIdentities(t.Context(), account, 10, nil)
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("ListIdentities = %+v, %v", page, err)
	}
	return account, page.Items
}

func TestRemoveOneOfTwo(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	account, ids := twoIdentities(t, e)
	if err := e.svc.RemoveIdentity(t.Context(), account, ids[1].ID); err != nil {
		t.Fatalf("RemoveIdentity: %v", err)
	}
	if got := e.identityCount(t, account); got != 1 {
		t.Errorf("identities = %d, want 1", got)
	}
	got := e.audit(t)
	if len(got) != 3 || got[2] != "identity.removed" {
		t.Errorf("audit = %v, want a final identity.removed", got)
	}
}

func TestRemoveTheLastIdentityIsRefused(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	account, ids := twoIdentities(t, e)
	if err := e.svc.RemoveIdentity(t.Context(), account, ids[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RemoveIdentity(t.Context(), account, ids[1].ID); !errors.Is(err, signin.ErrLastIdentity) {
		t.Fatalf("error = %v, want ErrLastIdentity", err)
	}
	if got := e.identityCount(t, account); got != 1 {
		t.Errorf("identities = %d, want 1", got)
	}
	if got := e.count(t, "audit_events"); got != 3 {
		t.Errorf("audit entries = %d, want 3", got)
	}
}

func TestRemoveAnIdentityOfAnotherAccountIsNotFound(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	_, ids := twoIdentities(t, e)
	bob := e.register(t, signin.ProviderGoogle, "g-2", "bob@example.org")
	for _, id := range []uuid.UUID{ids[0].ID, uuid.New()} {
		if err := e.svc.RemoveIdentity(t.Context(), bob, id); !errors.Is(err, signin.ErrNotFound) {
			t.Errorf("error = %v, want ErrNotFound", err)
		}
	}
	if got := e.count(t, "identities"); got != 3 {
		t.Errorf("identities = %d, want 3", got)
	}
}

func TestParallelRemovalsLeaveOneIdentity(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	account, ids := twoIdentities(t, e)
	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = e.svc.RemoveIdentity(t.Context(), account, ids[i].ID)
		}()
	}
	wg.Wait()
	ok, last := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, signin.ErrLastIdentity):
			last++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if ok != 1 || last != 1 {
		t.Errorf("succeeded %d, last-identity %d, want 1 and 1", ok, last)
	}
	if got := e.identityCount(t, account); got != 1 {
		t.Errorf("identities = %d, want 1", got)
	}
}

func TestListIdentitiesPages(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	account := e.register(t, signin.ProviderGoogle, "g-1", "anna@example.org")
	for _, sub := range []string{"m-1", "m-2"} {
		e.clk.Advance(time.Minute)
		if err := e.svc.Link(t.Context(), signin.ProviderMicrosoft, claimsFor(sub, sub+"@example.org"), account); err != nil {
			t.Fatal(err)
		}
	}
	var seen []string
	var cursor *signin.IdentityCursor
	pages := 0
	for {
		page, err := e.svc.ListIdentities(t.Context(), account, 2, cursor)
		if err != nil {
			t.Fatal(err)
		}
		pages++
		for _, i := range page.Items {
			seen = append(seen, i.Provider+":"+i.Email)
		}
		if page.Next == nil {
			break
		}
		cursor = page.Next
	}
	want := []string{"google:anna@example.org", "microsoft:m-1@example.org", "microsoft:m-2@example.org"}
	if pages != 2 || len(seen) != 3 || seen[0] != want[0] || seen[1] != want[1] || seen[2] != want[2] {
		t.Errorf("pages = %d, seen = %v, want %v", pages, seen, want)
	}
	// Another account sees none of them.
	other := e.register(t, signin.ProviderGoogle, "g-2", "bob@example.org")
	page, err := e.svc.ListIdentities(t.Context(), other, 10, nil)
	if err != nil || len(page.Items) != 1 {
		t.Errorf("other account = %+v, %v", page, err)
	}
}

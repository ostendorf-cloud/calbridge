// SPDX-License-Identifier: Elastic-2.0

package account_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/account"
	"github.com/ostendorf-cloud/calbridge/internal/connection"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/mail"
	"github.com/ostendorf-cloud/calbridge/internal/share"
)

// world is three accounts. A and B share in both directions, A has an open offer to the address
// of C, and B and C share with each other.
type world struct {
	A, B, C person
	// AB is the share A offered to B, BA the share B offered to A, BC the share between B and C.
	AB, BA, BC share.Share
	Open       share.Share
}

func newWorld(t *testing.T, e *env) world {
	t.Helper()
	w := world{A: e.person(t, "Annika Zeller-Unique"), B: e.person(t, "Ben Brandt"), C: e.person(t, "Cleo Conrad")}
	w.AB = e.shared(t, w.A, w.B)
	w.BA = e.shared(t, w.B, w.A)
	w.BC = e.shared(t, w.B, w.C)
	e.Time.Advance(time.Minute)
	w.Open, _ = e.offer(t, w.A, w.C.Email)
	e.Time.Advance(time.Minute)
	return w
}

// signIn gives a person two identities, a session and a sign-in under way that links an identity.
func (e *env) signIn(t *testing.T, p person) {
	t.Helper()
	now := e.Time.Now()
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{
			`INSERT INTO identities (id, account_id, provider, subject, email, created_at, last_used_at)
			VALUES ($1, $2, 'google', $3, $4, $5, $5), ($6, $2, 'microsoft', $7, $4, $5::timestamptz + interval '1 second', $5)`,
			[]any{uuid.New(), p.Account, "sub-" + p.Name, p.Email, now, uuid.New(), "msub-" + p.Name},
		},
		{
			`WITH passkey AS (
				INSERT INTO identities (id, account_id, provider, subject, email, created_at, last_used_at)
				VALUES ($1, $2, 'passkey', $3, '', $4::timestamptz + interval '2 seconds', $4) RETURNING id)
			INSERT INTO passkey_credentials (identity_id, public_key, sign_count, transports, aaguid, backup_eligible, backup_state, attestation_type, created_at, updated_at)
			SELECT id, '\x01', 3, '{internal}', $5, false, false, 'none', $4, $4 FROM passkey`,
			[]any{uuid.New(), p.Account, "pk-" + p.Name, now, make([]byte, 16)},
		},
		{
			`INSERT INTO passkey_ceremonies (id, browser_hash, kind, account_id, session_data, created_at, expires_at) VALUES ($1, $2, 'register', $3, '{}', $4, $5)`,
			[]any{uuid.New(), bytes.Repeat([]byte{7}, 32), p.Account, now, now.Add(time.Minute)},
		},
		{
			`INSERT INTO sessions (id, account_id, token_hash, created_at, last_seen_at, expires_at) VALUES ($1, $2, $3, $4, $4, $5)`,
			[]any{uuid.New(), p.Account, bytes.Repeat([]byte{9}, 32), now, now.Add(time.Hour)},
		},
		{
			`INSERT INTO signin_attempts (id, browser_hash, state_hash, nonce, code_verifier, provider, created_at, expires_at, link_account_id)
			VALUES ($1, $2, $2, 'n', 'v', 'google', $3, $4, $5)`,
			[]any{uuid.New(), bytes.Repeat([]byte{8}, 32), now, now.Add(time.Minute), p.Account},
		},
	} {
		if _, err := e.Pool.Exec(t.Context(), stmt.sql, stmt.args...); err != nil {
			t.Fatalf("fixture: %v", err)
		}
	}
}

func TestDeleteLeavesNoRowOfTheAccount(t *testing.T) {
	for _, path := range []string{"confirmation", "recent sign-in", "operator"} {
		t.Run(path, func(t *testing.T) {
			t.Run("with grants", func(t *testing.T) { checkErasure(t, path, true) })
			t.Run("without grants", func(t *testing.T) { checkErasure(t, path, false) })
		})
	}
}

func checkErasure(t *testing.T, path string, grants bool) {
	t.Helper()
	e := newEnv(t)
	w := newWorld(t, e)
	e.signIn(t, w.A)
	if grants {
		e.connect(t, w.A)
	}
	if got := e.rowsOf(t, w.A); len(got) < 10 {
		t.Fatalf("before the deletion only %v hold the account, so the walk reads too little", got)
	}
	if holders := e.holders(t); len(holders) < 10 {
		t.Fatalf("the catalog walk found %d foreign keys: %v", len(holders), holders)
	}
	if found := e.tablesHolding(t, w.A.Name); len(found) == 0 {
		t.Fatal("the name of A is in no table before the deletion, so the search reads too little")
	}

	e.deleteShared(t, w.A, path)

	if got := e.rowsOf(t, w.A); len(got) != 0 {
		t.Errorf("rows that still hold the account or its organization: %v", got)
	}
	// accounts-go keeps the account ID to record that cleanup finished.
	if found := e.tablesHolding(t, w.A.Account.String()); !slices.Equal(found, []string{"accounts_go.account_deletions"}) {
		t.Errorf("the account ID is in %v, want only the shared deletion record", found)
	}
	if n := count(t, e.Pool, `SELECT count(*) FROM accounts_go.account_deletions WHERE account_id = $1 AND completed_at IS NOT NULL`, w.A.Account); n != 1 {
		t.Errorf("got %d completed deletion records, want 1", n)
	}
	for _, needle := range []string{w.A.Name, w.A.Email, w.A.Org.String(), "acct-" + w.A.Name} {
		found := e.tablesHolding(t, needle)
		// The audit rows of the other side name the organization by its ID, and the tombstone
		// holds it. Nothing else may.
		if needle == w.A.Org.String() {
			if !slices.Equal(found, []string{"audit_events", "deleted_organizations"}) {
				t.Errorf("the ID of the organization is in %v, want the audit rows of the other side and the tombstone", found)
			}
			continue
		}
		if len(found) != 0 {
			t.Errorf("%q is still in %v", needle, found)
		}
	}
	// A's own audit rows went with its organization, and nothing names the account as actor.
	if n := count(t, e.Pool, `SELECT count(*) FROM audit_events WHERE organization_id = $1 OR actor_account_id = $2`, w.A.Org, w.A.Account); n != 0 {
		t.Errorf("%d audit rows of A remain", n)
	}
	if n := count(t, e.Pool, `SELECT count(*) FROM invitations WHERE email = $1`, w.A.Email); n != 0 {
		t.Errorf("%d invitations with the address of A remain", n)
	}
	if n := count(t, e.Pool, `SELECT count(*) FROM deleted_organizations WHERE id = $1 AND deleted_at > now() - interval '1 minute'`, w.A.Org); n != 1 {
		t.Errorf("the tombstone is missing or wrong: %d", n)
	}
}

func TestDeleteDoesNotTouchAnotherAccount(t *testing.T) {
	for _, path := range []string{"confirmation", "recent sign-in", "operator"} {
		t.Run(path, func(t *testing.T) { checkIsolation(t, path) })
	}
}

func checkIsolation(t *testing.T, path string) {
	t.Helper()
	e := newEnv(t)
	w := newWorld(t, e)
	e.sharedSession(t, w.B)
	e.sharedSession(t, w.C)
	e.connect(t, w.C)
	ids := []uuid.UUID{w.B.Account, w.C.Account}
	// Everything of B and C that does not involve A.
	snapshot := func() string {
		return dump(t, e.Pool, `SELECT a.* FROM accounts_go.accounts a WHERE id=ANY($1)`, ids) +
			dump(t, e.Pool, `SELECT s.* FROM accounts_go.sessions s WHERE account_id=ANY($1)`, ids) +
			dump(t, e.Pool, `SELECT i.* FROM accounts_go.oidc_identities i WHERE account_id=ANY($1)`, ids) +
			dump(t, e.Pool, `SELECT p.* FROM accounts_go.account_profiles p WHERE account_id=ANY($1)`, ids) +
			dump(t, e.Pool, `SELECT g.* FROM calendar_grants g WHERE organization_id=ANY($1)`, []uuid.UUID{w.B.Org, w.C.Org}) +
			dump(t, e.Pool, `SELECT 'calendar', c.* FROM calendars c WHERE organization_id = $1`, w.B.Org) +
			dump(t, e.Pool, `SELECT 'connection', c.* FROM connections c WHERE organization_id = $1`, w.B.Org) +
			dump(t, e.Pool, `SELECT 'copy', c.* FROM copies c WHERE organization_id = $1`, w.B.Org) +
			dump(t, e.Pool, `SELECT 'channel', c.* FROM push_channels c WHERE organization_id = $1`, w.B.Org) +
			dump(t, e.Pool, `SELECT 'account', a.* FROM accounts a WHERE id = ANY($1)`, []uuid.UUID{w.B.Account, w.C.Account}) +
			dump(t, e.Pool, `SELECT 'org', o.* FROM organizations o WHERE id = ANY($1)`, []uuid.UUID{w.B.Org, w.C.Org}) +
			dump(t, e.Pool, `SELECT 'member', m.* FROM organization_members m WHERE organization_id = ANY($1)`, []uuid.UUID{w.B.Org, w.C.Org}) +
			dump(t, e.Pool, `SELECT 'invitation', i.* FROM invitations i WHERE used_by_account_id = ANY($1)`, []uuid.UUID{w.B.Account, w.C.Account}) +
			dump(t, e.Pool, `SELECT 'share', s.* FROM shares s
				WHERE from_organization_id = ANY($1) AND to_organization_id = ANY($1)`, []uuid.UUID{w.B.Org, w.C.Org}) +
			dump(t, e.Pool, `SELECT 'audit', e.* FROM audit_events e
				WHERE organization_id = ANY($1) AND other_organization_id IS DISTINCT FROM $2`, []uuid.UUID{w.B.Org, w.C.Org}, w.A.Org)
	}
	e.connect(t, w.B)
	beforeSnapshot := snapshot()
	beforeB := e.audit(t, w.B)
	beforeC := e.audit(t, w.C)
	sharesOfB, err := listShares(t, e.Shares, w.B.Account, w.B.Org)
	if err != nil || len(sharesOfB) != 3 {
		t.Fatalf("B has %d shares before, %v", len(sharesOfB), err)
	}

	e.connect(t, w.A)
	e.deleteShared(t, w.A, path)

	if got := snapshot(); got != beforeSnapshot {
		t.Error("unrelated rows of B or C changed")
	}
	if got := e.audit(t, w.C); len(got) != len(beforeC) {
		t.Errorf("C has %d audit entries, had %d", len(got), len(beforeC))
	}
	// B has exactly one new entry for each share it had with A: share.ended, no actor, no name.
	after := e.audit(t, w.B)
	if len(after) != len(beforeB)+2 {
		t.Fatalf("B has %d audit entries, had %d, want two more", len(after), len(beforeB))
	}
	known := map[uuid.UUID]bool{}
	for _, entry := range beforeB {
		known[entry.ID] = true
	}
	ended := map[uuid.UUID]int{}
	for _, entry := range after {
		if known[entry.ID] {
			continue
		}
		if entry.Action != share.ActionEnded || entry.ActorAccountID != nil || entry.OtherName != "" {
			t.Errorf("new entry = %+v, want share.ended without an actor and without a name", entry)
		}
		ended[entry.SubjectID]++
	}
	if ended[w.AB.ID] != 1 || ended[w.BA.ID] != 1 || len(ended) != 2 {
		t.Errorf("ended entries by share = %v, want one each for %v and %v", ended, w.AB.ID, w.BA.ID)
	}
	// The older entries about A lost the name of A and the actor, and kept their place.
	for _, entry := range after {
		if entry.OtherName == w.A.Name {
			t.Errorf("an entry still names A: %+v", entry)
		}
	}
	// The shares with A are gone from the list of B, the share with C stays.
	list, err := listShares(t, e.Shares, w.B.Account, w.B.Org)
	if err != nil || len(list) != 1 || list[0].ID != w.BC.ID || list[0].State != share.StateAccepted {
		t.Errorf("shares of B after = %+v, %v", list, err)
	}
	// A's open offer to C is gone, and C never saw it.
	if list, err := listShares(t, e.Shares, w.C.Account, w.C.Org); err != nil || len(list) != 1 {
		t.Errorf("shares of C after = %+v, %v", list, err)
	}
}

func TestDeleteTwice(t *testing.T) {
	e := newEnv(t)
	w := newWorld(t, e)
	if _, err := e.Accounts.Delete(t.Context(), w.A.Account); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	everything := func() string {
		var out string
		for _, table := range []string{"accounts", "organizations", "organization_members", "invitations", "shares", "audit_events", "deleted_organizations"} {
			out += dump(t, e.Pool, "SELECT * FROM "+table) + "\n--\n"
		}
		return out
	}
	before := everything()
	if _, err := e.Accounts.Delete(t.Context(), w.A.Account); !errors.Is(err, account.ErrNotFound) {
		t.Errorf("second Delete = %v, want ErrNotFound", err)
	}
	if after := everything(); after != before {
		t.Errorf("the second deletion changed rows:\n%s\n%s", before, after)
	}
}

func TestDeleteUnknown(t *testing.T) {
	e := newEnv(t)
	w := newWorld(t, e)
	before := dump(t, e.Pool, "SELECT * FROM audit_events") + dump(t, e.Pool, "SELECT * FROM deleted_organizations")
	for _, id := range []uuid.UUID{uuid.New(), w.A.Org} {
		if _, err := e.Accounts.Delete(t.Context(), id); !errors.Is(err, account.ErrNotFound) {
			t.Errorf("Delete(%v) = %v, want ErrNotFound", id, err)
		}
	}
	if after := dump(t, e.Pool, "SELECT * FROM audit_events") + dump(t, e.Pool, "SELECT * FROM deleted_organizations"); after != before {
		t.Error("an unknown ID changed rows")
	}
	if n := count(t, e.Pool, `SELECT count(*) FROM accounts`); n != 3 {
		t.Errorf("%d accounts, want 3", n)
	}
}

// TestDeleteWhileOffering runs an offer and the deletion of the same account at the same time,
// many times. The offer fails or is gone with the account. No round fails for another reason, and
// no row of the account remains.
func TestDeleteWhileOffering(t *testing.T) {
	e := newEnv(t)
	for round := range 15 {
		a := e.person(t, "Anna Round "+string(rune('A'+round)))
		var wg sync.WaitGroup
		var offerErr, deleteErr error
		release := make(chan struct{})
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-release
			_, offerErr = e.Shares.Offer(t.Context(), a.Account, a.Org, "someone@example.org", share.LevelBusy)
		}()
		go func() {
			defer wg.Done()
			<-release
			_, deleteErr = e.Accounts.Delete(t.Context(), a.Account)
		}()
		close(release)
		wg.Wait()

		if deleteErr != nil {
			t.Fatalf("round %d: Delete = %v", round, deleteErr)
		}
		if offerErr != nil && !errors.Is(offerErr, share.ErrNotFound) {
			t.Fatalf("round %d: Offer = %v, want nil or ErrNotFound", round, offerErr)
		}
		if got := e.rowsOf(t, a); len(got) != 0 {
			t.Fatalf("round %d: rows of the account remain: %v", round, got)
		}
	}
}

func TestDeleteBeforeOfferMail(t *testing.T) {
	e := newEnv(t)
	a := e.person(t, "Anna")

	cfg := e.Shares.Pool.Config()
	acquisitions := 0
	var pending bool
	var deleteErr error
	cfg.PrepareConn = func(ctx context.Context, _ *pgx.Conn) (bool, error) {
		acquisitions++
		if acquisitions == 2 {
			// The offer transaction committed before the mail path acquired a connection.
			pending, deleteErr = e.Accounts.Delete(ctx, a.Account)
		}
		return true, nil
	}
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	e.Shares.Pool = pool

	offer, err := e.Shares.Offer(t.Context(), a.Account, a.Org, "someone@example.org", share.LevelBusy)
	if acquisitions != 2 || pending || deleteErr != nil {
		t.Fatalf("delete between offer and mail: acquisitions = %d, pending = %t, err = %v", acquisitions, pending, deleteErr)
	}
	if !errors.Is(err, share.ErrNotFound) || offer.ID != uuid.Nil {
		t.Errorf("Offer = (%s, %v), want no offer and ErrNotFound", offer.ID, err)
	}
	if n := len(e.Mail.Messages()); n != 0 {
		t.Errorf("sent %d messages after deletion, want none", n)
	}
}

func TestOfferMailConnectionFailureKeepsOffer(t *testing.T) {
	e := newEnv(t)
	a := e.person(t, "Anna")

	cfg := e.Shares.Pool.Config()
	acquisitions := 0
	cfg.PrepareConn = func(context.Context, *pgx.Conn) (bool, error) {
		acquisitions++
		if acquisitions == 2 {
			return false, errors.New("mail transaction connection lost")
		}
		return true, nil
	}
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	e.Shares.Pool = pool

	offer, err := e.Shares.Offer(t.Context(), a.Account, a.Org, "someone@example.org", share.LevelBusy)
	if !errors.Is(err, share.ErrNotify) || offer.ID == uuid.Nil {
		t.Fatalf("Offer = (%s, %v), want a saved offer and ErrNotify", offer.ID, err)
	}
	if n := count(t, e.Pool, `SELECT count(*) FROM shares`); n != 1 {
		t.Errorf("stored %d shares, want one", n)
	}
	if n := count(t, e.Pool, `SELECT count(*) FROM shares WHERE id = $1`, offer.ID); n != 1 {
		t.Errorf("returned offer %s is missing", offer.ID)
	}
	if n := len(e.Mail.Messages()); n != 0 {
		t.Errorf("sent %d messages, want none", n)
	}
}

type offerMailSender func(context.Context, mail.Message) error

func (send offerMailSender) Send(ctx context.Context, msg mail.Message) error {
	return send(ctx, msg)
}

func TestSentOfferSurvivesMailTransactionCommitFailure(t *testing.T) {
	e := newEnv(t)
	a := e.person(t, "Anna")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	e.Shares.Mail = offerMailSender(func(ctx context.Context, msg mail.Message) error {
		defer cancel()
		return e.Mail.Send(ctx, msg)
	})

	offer, err := e.Shares.Offer(ctx, a.Account, a.Org, "someone@example.org", share.LevelBusy)
	if err != nil || offer.ID == uuid.Nil {
		t.Fatalf("Offer = (%s, %v), want the saved offer and success", offer.ID, err)
	}
	if n := len(e.Mail.Messages()); n != 1 {
		t.Errorf("sent %d messages, want one", n)
	}
}

func TestOfferMailBlocksDeletionButNotOtherOffers(t *testing.T) {
	e := newEnv(t)
	a := e.person(t, "Anna")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	sending := make(chan struct{})
	release := make(chan struct{})
	const recipient = "blocked@example.org"
	e.Shares.Mail = offerMailSender(func(ctx context.Context, msg mail.Message) error {
		if msg.To == recipient {
			close(sending)
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return e.Mail.Send(ctx, msg)
	})

	firstOffer := make(chan error, 1)
	go func() {
		_, err := e.Shares.Offer(ctx, a.Account, a.Org, recipient, share.LevelBusy)
		firstOffer <- err
	}()
	select {
	case <-sending:
	case err := <-firstOffer:
		t.Fatalf("first offer returned before SMTP: %v", err)
	case <-ctx.Done():
		t.Fatal("first offer did not reach SMTP")
	}

	if _, err := e.Shares.Offer(ctx, a.Account, a.Org, "second@example.org", share.LevelBusy); err != nil {
		t.Fatalf("second Offer while the first is sending: %v", err)
	}

	type deletion struct {
		pending bool
		err     error
	}
	deleted := make(chan deletion, 1)
	go func() {
		pending, err := e.Accounts.Delete(ctx, a.Account)
		deleted <- deletion{pending: pending, err: err}
	}()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var blocked bool
		err := e.Accounts.Pool.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM pg_stat_activity
				WHERE datname = current_database()
				  AND query LIKE '-- name: LockOpenSharesForOrganization%'
				  AND cardinality(pg_blocking_pids(pid)) > 0
			)
		`).Scan(&blocked)
		if err != nil {
			t.Fatalf("check for deletion waiting on the share: %v", err)
		}
		if blocked {
			break
		}
		select {
		case result := <-deleted:
			t.Fatalf("Delete returned during SMTP: %+v", result)
		case <-ctx.Done():
			t.Fatal("deletion did not wait for the share lock")
		case <-ticker.C:
		}
	}
	close(release)

	select {
	case err := <-firstOffer:
		if err != nil {
			t.Fatalf("first Offer: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("first offer did not finish")
	}
	select {
	case result := <-deleted:
		if result.pending || result.err != nil {
			t.Fatalf("Delete = (%t, %v), want completed deletion", result.pending, result.err)
		}
	case <-ctx.Done():
		t.Fatal("deletion did not finish")
	}
}

func TestPurge(t *testing.T) {
	e := newEnv(t)
	w := newWorld(t, e)
	if _, err := e.Accounts.Delete(t.Context(), w.A.Account); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	aboutA := func() int {
		return count(t, e.Pool, `SELECT count(*) FROM audit_events WHERE other_organization_id = $1`, w.A.Org)
	}
	aboutC := func() int {
		return count(t, e.Pool, `SELECT count(*) FROM audit_events WHERE organization_id = $1 AND other_organization_id = $2`, w.B.Org, w.C.Org)
	}
	tombstones := func() int { return count(t, e.Pool, `SELECT count(*) FROM deleted_organizations`) }
	rows := aboutA()
	if rows == 0 || aboutC() == 0 || tombstones() != 1 {
		t.Fatalf("setup: %d rows about A, %d about C, %d tombstones", rows, aboutC(), tombstones())
	}

	// The tombstone carries the time of the database, so the test moves the deletion back.
	// The retention is set in purge_deleted_organizations, and the constant must match it: this
	// test fails when one changes without the other.
	ageTombstones := func(d time.Duration) {
		t.Helper()
		if _, err := e.Pool.Exec(t.Context(), `UPDATE deleted_organizations SET deleted_at = deleted_at - make_interval(secs => $1)`, d.Seconds()); err != nil {
			t.Fatal(err)
		}
	}
	ageTombstones(account.AuditRetentionAfterDeletion - time.Hour)
	if n, err := e.Accounts.PurgeDeleted(t.Context()); err != nil || n != 0 {
		t.Fatalf("purge just before the retention = %d, %v, want nothing", n, err)
	}
	if aboutA() != rows || tombstones() != 1 {
		t.Errorf("just before the retention: %d rows about A, %d tombstones, want %d and 1", aboutA(), tombstones(), rows)
	}

	ageTombstones(2 * time.Hour)
	other := aboutC()
	n, err := e.Accounts.PurgeDeleted(t.Context())
	if err != nil || n != rows+1 {
		t.Fatalf("purge just after the retention = %d, %v, want %d", n, err, rows+1)
	}
	if aboutA() != 0 || tombstones() != 0 {
		t.Errorf("just after the retention: %d rows about A, %d tombstones, want none", aboutA(), tombstones())
	}
	if aboutC() != other {
		t.Errorf("the rows of B about C changed: %d, want %d", aboutC(), other)
	}
	if n, err := e.Accounts.PurgeDeleted(t.Context()); err != nil || n != 0 {
		t.Errorf("the second purge = %d, %v, want nothing", n, err)
	}
}

func TestAccountsThatAreNotDeletedKeepTheirRowsThroughAPurge(t *testing.T) {
	e := newEnv(t)
	w := newWorld(t, e)
	before := len(e.audit(t, w.B))
	if n, err := e.Accounts.PurgeDeleted(t.Context()); err != nil || n != 0 {
		t.Fatalf("purge = %d, %v, want nothing", n, err)
	}
	if got := len(e.audit(t, w.B)); got != before {
		t.Errorf("B has %d audit entries, had %d", got, before)
	}
}

// TestPurgeIgnoresATombstoneOfALiveOrganization: a tombstone for an organization that still exists
// is never purged, however old, so the audit rows of that organization's partners stay.
func TestPurgeIgnoresATombstoneOfALiveOrganization(t *testing.T) {
	e := newEnv(t)
	w := newWorld(t, e)
	if _, err := e.Pool.Exec(t.Context(), `INSERT INTO deleted_organizations (id, deleted_at) VALUES ($1, now() - interval '400 days')`, w.A.Org); err != nil {
		t.Fatal(err)
	}
	before := count(t, e.Pool, `SELECT count(*) FROM audit_events`)
	if n, err := e.Accounts.PurgeDeleted(t.Context()); err != nil || n != 0 {
		t.Fatalf("purge = %d, %v, want nothing", n, err)
	}
	if after := count(t, e.Pool, `SELECT count(*) FROM audit_events`); after != before {
		t.Errorf("audit rows: %d, want %d", after, before)
	}
}

// TestTheAPIRoleCannotForgeATombstone: the API role has no right on the table, and a purge needs
// no argument, so it cannot erase the history of a live organization.
func TestTheAPIRoleCannotForgeATombstone(t *testing.T) {
	e := newEnv(t)
	w := newWorld(t, e)
	_, err := e.Accounts.Pool.Exec(t.Context(), `INSERT INTO deleted_organizations (id, deleted_at) VALUES ($1, now() - interval '400 days')`, w.A.Org)
	if err == nil {
		t.Fatal("the API role wrote a tombstone")
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Errorf("error = %v, want permission denied", err)
	}
}

func TestDeleteOfAConnectedAccountIsPending(t *testing.T) {
	e := newEnv(t)
	w := newWorld(t, e)
	e.signIn(t, w.A)
	fx := e.connect(t, w.A)
	e.connect(t, w.B)

	pending, err := e.Accounts.Delete(t.Context(), w.A.Account)
	if err != nil || !pending {
		t.Fatalf("Delete = %v, %v, want pending", pending, err)
	}
	if got := count(t, e.Pool, `SELECT count(*) FROM accounts WHERE id = $1 AND state = 'deleting' AND deletion_requested_at = $2`, w.A.Account, e.Time.Now()); got != 1 {
		t.Errorf("the account is not marked: %d", got)
	}
	if n := count(t, e.Pool, `SELECT count(*) FROM sessions WHERE account_id = $1`, w.A.Account); n != 0 {
		t.Errorf("%d sessions remain", n)
	}
	if n := count(t, e.Pool, `SELECT count(*) FROM connections WHERE id = $1 AND state = 'ending'`, fx.Connection); n != 1 {
		t.Errorf("the connection is not ending")
	}
	if n := count(t, e.Pool, `SELECT count(*) FROM connections WHERE organization_id = $1 AND state <> 'ending'`, w.B.Org); n != 1 {
		t.Errorf("the connection of B changed")
	}
	// Everything else is still there: the copies wait for the worker.
	for query, want := range map[string]int{
		`SELECT count(*) FROM calendar_grants WHERE organization_id = $1`: 1,
		`SELECT count(*) FROM copies WHERE organization_id = $1`:          1,
		`SELECT count(*) FROM push_channels WHERE organization_id = $1`:   1,
		`SELECT count(*) FROM identities WHERE account_id = $1`:           3,
	} {
		arg := w.A.Org
		if strings.Contains(query, "identities") {
			arg = w.A.Account
		}
		if got := count(t, e.Pool, query, arg); got != want {
			t.Errorf("%s = %d, want %d", query, got, want)
		}
	}
	if n := count(t, e.Pool, `SELECT count(*) FROM shares WHERE (from_organization_id = $1 OR to_organization_id = $1) AND state <> 'ended'`, w.A.Org); n != 0 {
		t.Error("shares still open after the first phase")
	}

	before := dump(t, e.Pool, `SELECT * FROM accounts`) + dump(t, e.Pool, `SELECT * FROM connections`) + dump(t, e.Pool, `SELECT * FROM audit_events`)
	e.Time.Advance(time.Hour)
	pending, err = e.Accounts.Delete(t.Context(), w.A.Account)
	if err != nil || !pending {
		t.Fatalf("second Delete = %v, %v, want pending", pending, err)
	}
	if after := dump(t, e.Pool, `SELECT * FROM accounts`) + dump(t, e.Pool, `SELECT * FROM connections`) + dump(t, e.Pool, `SELECT * FROM audit_events`); after != before {
		t.Error("the second Delete changed rows")
	}
}

func TestDeleteWithoutCalendarAccountsFinishesAtOnce(t *testing.T) {
	e := newEnv(t)
	w := newWorld(t, e)
	pending, err := e.Accounts.Delete(t.Context(), w.A.Account)
	if err != nil || pending {
		t.Fatalf("Delete = %v, %v, want done", pending, err)
	}
	if got := e.rowsOf(t, w.A); len(got) != 0 {
		t.Errorf("rows remain: %v", got)
	}
}

func TestFinishWaitsForConnections(t *testing.T) {
	e := newEnv(t)
	w := newWorld(t, e)
	e.connect(t, w.A)
	if _, err := e.Accounts.Delete(t.Context(), w.A.Account); err != nil {
		t.Fatal(err)
	}
	e.Time.Advance(day)
	if err := e.Accounts.FinishDeletions(t.Context()); err != nil {
		t.Fatalf("FinishDeletions: %v", err)
	}
	if n := count(t, e.Pool, `SELECT count(*) FROM accounts WHERE id = $1`, w.A.Account); n != 1 {
		t.Error("the account was deleted while its copies remain")
	}
	if n := count(t, e.Pool, `SELECT count(*) FROM copies WHERE organization_id = $1`, w.A.Org); n != 1 {
		t.Error("the copy went")
	}
	if got := e.Google.Revoked(); len(got) != 0 {
		t.Errorf("revoked %v while copies remain", got)
	}
}

func TestFinishRevokesStopsChannelsAndDeletes(t *testing.T) {
	e := newEnv(t)
	w := newWorld(t, e)
	fx := e.connect(t, w.A)
	if _, err := e.Accounts.Delete(t.Context(), w.A.Account); err != nil {
		t.Fatal(err)
	}
	e.workerRemovesCopies(t, w.A)
	if err := e.Accounts.FinishDeletions(t.Context()); err != nil {
		t.Fatalf("FinishDeletions: %v", err)
	}
	if got := e.Google.Revoked(); !slices.Equal(got, []string{"refresh-" + w.A.Name}) {
		t.Errorf("revoked = %v, want the refresh token of A", got)
	}
	if got := e.Google.Stopped(); !slices.Equal(got, []string{fx.Channel.String() + "/res-1"}) {
		t.Errorf("stopped = %v, want the channel", got)
	}
	if got := e.rowsOf(t, w.A); len(got) != 0 {
		t.Errorf("rows remain: %v", got)
	}
	// Nothing is left to do.
	if err := e.Accounts.FinishDeletions(t.Context()); err != nil {
		t.Fatalf("second FinishDeletions: %v", err)
	}
	if len(e.Google.Revoked()) != 1 {
		t.Error("revoked again after the deletion")
	}
}

func TestFinishRetriesAFailedRevocation(t *testing.T) {
	e := newEnv(t)
	w := newWorld(t, e)
	e.connect(t, w.A)
	e.Google.SetRevokeError(&connector.Error{Code: connector.CodeUnavailable})
	if _, err := e.Accounts.Delete(t.Context(), w.A.Account); err != nil {
		t.Fatal(err)
	}
	e.workerRemovesCopies(t, w.A)

	for range 2 {
		e.Time.Advance(day)
		if err := e.Accounts.FinishDeletions(t.Context()); err != nil {
			t.Fatalf("FinishDeletions: %v", err)
		}
		if n := count(t, e.Pool, `SELECT count(*) FROM accounts WHERE id = $1`, w.A.Account); n != 1 {
			t.Fatal("the account was deleted while the revocation fails")
		}
	}
	if n := len(e.Google.Revoked()); n != 2 {
		t.Errorf("revoke tried %d times, want once for each call", n)
	}
	// The provider answers again: the next call finishes before the deadline.
	e.Google.SetRevokeError(nil)
	e.Time.Advance(day)
	if err := e.Accounts.FinishDeletions(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := e.rowsOf(t, w.A); len(got) != 0 {
		t.Errorf("rows remain: %v", got)
	}
}

func TestFinishDeletesAnywayAfterTheDeadline(t *testing.T) {
	e := newEnv(t)
	w := newWorld(t, e)
	e.connect(t, w.A)
	e.Google.SetRevokeError(&connector.Error{Code: connector.CodeUnavailable})
	if _, err := e.Accounts.Delete(t.Context(), w.A.Account); err != nil {
		t.Fatal(err)
	}
	// The worker never removed the copy, and the revocation fails.
	e.Time.Advance(account.DeletionDeadline - time.Minute)
	if err := e.Accounts.FinishDeletions(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := count(t, e.Pool, `SELECT count(*) FROM accounts WHERE id = $1`, w.A.Account); n != 1 {
		t.Fatal("the account was deleted before the deadline")
	}
	e.Time.Advance(time.Minute)
	if err := e.Accounts.FinishDeletions(t.Context()); err != nil {
		t.Fatalf("FinishDeletions: %v", err)
	}
	if got := e.rowsOf(t, w.A); len(got) != 0 {
		t.Errorf("rows remain: %v", got)
	}
	if n := count(t, e.Pool, `SELECT count(*) FROM copies WHERE organization_id = $1`, w.A.Org); n != 0 {
		t.Errorf("%d copies remain", n)
	}
}

func TestFinishAfterAnotherReplica(t *testing.T) {
	e := newEnv(t)
	w := newWorld(t, e)
	e.connect(t, w.A)
	if _, err := e.Accounts.Delete(t.Context(), w.A.Account); err != nil {
		t.Fatal(err)
	}
	e.workerRemovesCopies(t, w.A)
	errs := make(chan error, 3)
	for range 3 {
		go func() { errs <- e.Accounts.FinishDeletions(context.WithoutCancel(t.Context())) }()
	}
	for range 3 {
		if err := <-errs; err != nil {
			t.Errorf("FinishDeletions: %v", err)
		}
	}
	if got := e.rowsOf(t, w.A); len(got) != 0 {
		t.Errorf("rows remain: %v", got)
	}
	if err := e.Accounts.FinishDeletions(t.Context()); err != nil {
		t.Errorf("FinishDeletions after the deletion: %v", err)
	}
}

func TestSharedDeletionDeadline(t *testing.T) {
	for _, side := range []string{"source", "target"} {
		t.Run(side, func(t *testing.T) {
			e := newEnv(t)
			w := newWorld(t, e)
			a, b := e.connect(t, w.A), e.connect(t, w.B)
			ctx := t.Context()
			if _, err := e.Shares.Change(ctx, w.A.Account, w.A.Org, w.AB.ID, nil, &a.Source); err != nil {
				t.Fatal(err)
			}
			svc := connection.Service{Pool: e.Shares.Pool, Now: e.Time.Now, MaxPerOrganization: 20, Connectors: connection.Connectors{"google": struct{}{}}}
			linked, err := svc.Create(ctx, w.B.Account, w.B.Org, connection.Create{ShareID: &w.AB.ID, TargetCalendarID: b.Target})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.Pool.Exec(ctx, `UPDATE connection_sync_state SET last_error_code='forbidden', last_error_side='source' WHERE connection_id=$1`, linked.ID); err != nil {
				t.Fatal(err)
			}
			export, err := e.Accounts.Export(ctx, w.B.Account)
			if err != nil {
				t.Fatal(err)
			}
			if len(export.Connections) != 2 {
				t.Fatal("missing connection")
			}
			for _, c := range export.Connections {
				if c.ID == linked.ID && (c.ShareID == nil || *c.ShareID != w.AB.ID || c.SourceCalendarID != uuid.Nil || c.LastErrorCode != nil) {
					t.Fatal("foreign endpoint in export")
				}
			}
			deleting, other := w.A, b
			if side == "target" {
				deleting, other = w.B, a
			}
			if _, err := e.Accounts.Delete(ctx, deleting.Account); err != nil {
				t.Fatal(err)
			}
			if count(t, e.Pool, `SELECT count(*) FROM connections WHERE id=$1 AND state='ending'`, linked.ID) != 1 {
				t.Fatal("shared connection still active")
			}
			e.Time.Advance(account.DeletionDeadline)
			if err := e.Accounts.FinishDeletions(ctx); err != nil {
				t.Fatal(err)
			}
			if count(t, e.Pool, `SELECT count(*) FROM connections WHERE id=$1`, linked.ID) != 0 || count(t, e.Pool, `SELECT count(*) FROM copies WHERE id=$1`, other.Copy) != 1 {
				t.Fatal("deadline affected the wrong connections")
			}
		})
	}
}

func TestGoogleGrantUsedElsewhere(t *testing.T) {
	for _, tc := range []struct {
		name    string
		revoked int
	}{{"active", 0}, {"attention", 1}, {"both deleting", 2}} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			w := newWorld(t, e)
			a := e.connect(t, w.A)
			b := e.connect(t, w.B)
			ctx := t.Context()
			if _, err := e.Pool.Exec(ctx, `UPDATE calendar_grants SET provider_account_id=(SELECT provider_account_id FROM calendar_grants WHERE id=$1) WHERE id=$2`, a.Grant, b.Grant); err != nil {
				t.Fatal(err)
			}
			if tc.name == "attention" {
				if _, err := e.Pool.Exec(ctx, `UPDATE calendar_grants SET status='needs_attention',status_reason='reauthorize' WHERE id=$1`, b.Grant); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "both deleting" {
				if _, err := e.Accounts.Delete(ctx, w.B.Account); err != nil {
					t.Fatal(err)
				}
				e.workerRemovesCopies(t, w.B)
			}
			otherGrant := func() string {
				return dump(t, e.Pool, `SELECT g.* FROM calendar_grants g WHERE id=$1`, b.Grant)
			}
			before := otherGrant()
			e.deleteShared(t, w.A, "confirmation")
			if tc.name != "both deleting" && (before == "" || otherGrant() != before) {
				t.Error("the other Google grant changed")
			}
			if n := len(e.Google.Revoked()); n != tc.revoked {
				t.Errorf("revocations = %d, want %d", n, tc.revoked)
			}
		})
	}
}

// SPDX-License-Identifier: Elastic-2.0

package push_test

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/push"
)

const microsoftAddress = "https://api.example.com/v1/push/microsoft"

// renewingProvider is a fakeProvider that renews channels in place, as Microsoft does.
type renewingProvider struct {
	*fakeProvider
	mu      sync.Mutex
	renewed []string
	err     error
}

func (p *renewingProvider) RenewChannel(_ context.Context, _ connector.Credential, _, resourceID string) (connector.WatchResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.renewed = append(p.renewed, resourceID)
	if p.err != nil {
		return connector.WatchResult{}, p.err
	}
	return connector.WatchResult{ResourceID: resourceID, Expires: p.now().Add(70 * time.Hour)}, nil
}

func (p *renewingProvider) calls() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.renewed...)
}

// microsoftSource makes a Microsoft calendar that is the source of an active connection.
func (e *env) microsoftSource(t *testing.T, name string) uuid.UUID {
	t.Helper()
	grant, err := e.store.CreateGrant(t.Context(), e.org, e.account, push.Microsoft, connector.Account{ID: name}, connector.Credential{
		AccessToken: config.Secret("tok"), RefreshToken: "r", Expiry: e.clock.now().Add(1000 * time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	src := e.calendar(t, grant, name, true)
	e.connection(t, src, e.calendar(t, e.grant(t, name+"-target"), name+"-target", true), "active")
	return src
}

func (e *env) microsoftKeeper(p push.Provider) *push.Keeper {
	return &push.Keeper{
		Store: e.store, Name: push.Microsoft, Provider: p, Address: microsoftAddress, Interval: time.Minute,
		Logger: e.logger, Now: e.clock.now,
	}
}

// subscribed runs the keeper for one Microsoft source and returns the clientState it sent.
func (e *env) subscribed(t *testing.T) (*renewingProvider, *push.Keeper, uuid.UUID, string) {
	t.Helper()
	cal := e.microsoftSource(t, "ms")
	p := &renewingProvider{fakeProvider: e.prov}
	k := e.microsoftKeeper(p)
	k.Tick(t.Context())
	watches := e.prov.watched()
	if len(watches) != 1 || watches[0].channel.Address != microsoftAddress {
		t.Fatalf("watched = %+v", watches)
	}
	return p, k, cal, watches[0].channel.Token
}

func TestKeeperClaimsOnlyGrantsOfItsProvider(t *testing.T) {
	e := newEnv(t)
	e.source(t, "google-source")
	e.microsoftSource(t, "ms-source")
	p := &renewingProvider{fakeProvider: e.prov}
	e.microsoftKeeper(p).Tick(t.Context())

	watches := e.prov.watched()
	if len(watches) != 1 || watches[0].calendar != "ms-source" {
		t.Fatalf("watched = %+v, want the Microsoft source only", watches)
	}
	var provider string
	if err := e.owner.QueryRow(t.Context(), `SELECT provider FROM push_channels`).Scan(&provider); err != nil || provider != push.Microsoft {
		t.Errorf("provider = %q, %v", provider, err)
	}
}

func TestKeeperRenewsADueSubscriptionInPlace(t *testing.T) {
	e := newEnv(t)
	p, k, _, _ := e.subscribed(t)
	before := e.channels(t)[0]

	e.clock.set(before.RenewAt.Add(time.Minute))
	k.Tick(t.Context())

	rows := e.channels(t)
	if len(rows) != 1 || rows[0].ID != before.ID || rows[0].ResourceID != before.ResourceID {
		t.Fatalf("channels = %+v, want the one of before", rows)
	}
	if !rows[0].ExpiresAt.After(before.ExpiresAt) || !rows[0].RenewAt.After(e.clock.now()) {
		t.Errorf("expires %v, renew %v", rows[0].ExpiresAt, rows[0].RenewAt)
	}
	if got := p.calls(); len(got) != 1 || got[0] != before.ResourceID {
		t.Errorf("renewed = %v", got)
	}
	if len(e.prov.watched()) != 1 || len(e.prov.stopped()) != 0 {
		t.Errorf("watched %d, stopped %d", len(e.prov.watched()), len(e.prov.stopped()))
	}
}

func TestKeeperSubscribesAgainWhenTheRenewalFindsNothing(t *testing.T) {
	e := newEnv(t)
	p, k, _, _ := e.subscribed(t)
	before := e.channels(t)[0]
	p.err = &connector.Error{Code: connector.CodeNotFound}

	e.clock.set(before.RenewAt.Add(time.Minute))
	k.Tick(t.Context())

	rows := e.channels(t)
	if len(rows) != 1 || rows[0].ID == before.ID || len(e.prov.watched()) != 2 {
		t.Errorf("channels = %+v, watched %d", rows, len(e.prov.watched()))
	}
}

func TestKeeperKeepsASubscriptionWhoseRenewalFails(t *testing.T) {
	for _, tt := range []struct {
		code   connector.Code
		status string
	}{
		{connector.CodeThrottled, "ok"},
		{connector.CodeReauthorize, "needs_attention"},
	} {
		t.Run(string(tt.code), func(t *testing.T) {
			e := newEnv(t)
			p, k, cal, _ := e.subscribed(t)
			before := e.channels(t)[0]
			p.err = &connector.Error{Code: tt.code}

			e.clock.set(before.RenewAt.Add(time.Minute))
			k.Tick(t.Context())

			rows := e.channels(t)
			if len(rows) != 1 || rows[0].ID != before.ID || len(e.prov.watched()) != 1 {
				t.Errorf("channels = %+v, watched %d", rows, len(e.prov.watched()))
			}
			if status, _ := e.grantStatus(t, e.grantOf(t, cal)); status != tt.status {
				t.Errorf("grant status = %s, want %s", status, tt.status)
			}
		})
	}
}

// queryCounter counts the statements of a pool.
type queryCounter struct{ n atomic.Int32 }

func (c *queryCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.n.Add(1)
	return ctx
}

func (*queryCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (e *env) receiver(pool *pgxpool.Pool) (*push.Receiver, *push.Trigger) {
	trigger := push.NewTrigger(nil, push.QueueSize, nil, e.logger)
	return &push.Receiver{
		Channels: &push.Channels{Pool: pool, Now: e.clock.now}, Trigger: trigger, Logger: e.logger,
	}, trigger
}

func TestReceiveMicrosoft(t *testing.T) {
	e := newEnv(t)
	_, k, _, state := e.subscribed(t)
	row := e.channels(t)[0]
	r, trigger := e.receiver(e.api)

	t.Run("wrong state and unknown subscription change nothing", func(t *testing.T) {
		for _, event := range []string{"", push.EventReauthorizationRequired, push.EventSubscriptionRemoved} {
			r.ReceiveMicrosoft(t.Context(), []push.Notification{
				{ResourceID: row.ResourceID, Token: "wrong", State: event},
				{ResourceID: "unknown", Token: state, State: event},
			})
		}
		if rows := e.channels(t); len(rows) != 1 || !rows[0].RenewAt.Equal(row.RenewAt) || trigger.Pending() != 0 {
			t.Errorf("channels = %+v, pending %d", rows, trigger.Pending())
		}
	})
	t.Run("the Google webhook does not take it", func(t *testing.T) {
		_, _, ok, err := r.Channels.Verify(t.Context(), push.Notification{ChannelID: row.ID.String(), Token: state, ResourceID: row.ResourceID})
		if err != nil || ok {
			t.Errorf("Verify = %v, %v", ok, err)
		}
	})
	t.Run("a change starts a pass", func(t *testing.T) {
		r.ReceiveMicrosoft(t.Context(), []push.Notification{{ResourceID: row.ResourceID, Token: state}})
		if trigger.Pending() != 1 {
			t.Errorf("pending = %d", trigger.Pending())
		}
	})
	t.Run("reauthorizationRequired makes it due", func(t *testing.T) {
		r.ReceiveMicrosoft(t.Context(), []push.Notification{{ResourceID: row.ResourceID, Token: state, State: push.EventReauthorizationRequired}})
		if got := e.channels(t)[0].RenewAt; !got.Equal(e.clock.now()) {
			t.Errorf("renew at = %v, want now", got)
		}
	})
	t.Run("subscriptionRemoved deletes it and the keeper makes a new one", func(t *testing.T) {
		r.ReceiveMicrosoft(t.Context(), []push.Notification{{ResourceID: row.ResourceID, Token: state, State: push.EventSubscriptionRemoved}})
		if rows := e.channels(t); len(rows) != 0 {
			t.Fatalf("channels = %+v", rows)
		}
		k.Tick(t.Context())
		if rows := e.channels(t); len(rows) != 1 || rows[0].ID == row.ID {
			t.Errorf("channels = %+v", rows)
		}
	})
	if strings.Contains(e.logs.String(), state) {
		t.Errorf("the clientState shows in the log:\n%s", e.logs.String())
	}
}

func TestReceiveMicrosoftIgnoresAnExpiredSubscription(t *testing.T) {
	e := newEnv(t)
	_, _, _, state := e.subscribed(t)
	row := e.channels(t)[0]
	r, trigger := e.receiver(e.api)
	e.clock.set(row.ExpiresAt.Add(time.Second))

	r.ReceiveMicrosoft(t.Context(), []push.Notification{{ResourceID: row.ResourceID, Token: state}})
	if trigger.Pending() != 0 {
		t.Errorf("pending = %d", trigger.Pending())
	}
}

func TestABodyWithManyUnknownSubscriptionsMakesOneQuery(t *testing.T) {
	e := newEnv(t)
	counter := &queryCounter{}
	cfg := e.api.Config().Copy()
	cfg.ConnConfig.Tracer = counter
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	r, trigger := e.receiver(pool)

	ns := make([]push.Notification, 1001)
	for i := range ns {
		ns[i] = push.Notification{ResourceID: "unknown-" + strconv.Itoa(i), Token: "x", State: push.EventSubscriptionRemoved}
	}
	r.ReceiveMicrosoft(t.Context(), ns)
	if got := counter.n.Load(); got != 1 || trigger.Pending() != 0 {
		t.Errorf("queries = %d, pending %d", got, trigger.Pending())
	}
}

func TestReceiveMicrosoftTreatsAnIDNoSubscriptionCanHaveAsUnknown(t *testing.T) {
	e := newEnv(t)
	_, _, _, state := e.subscribed(t)
	row := e.channels(t)[0]
	r, trigger := e.receiver(e.api)

	r.ReceiveMicrosoft(t.Context(), []push.Notification{
		{ResourceID: "a\x00b", Token: state},
		{ResourceID: strings.Repeat("a", 10_000), Token: state},
		{ResourceID: row.ResourceID, Token: state},
	})
	if trigger.Pending() != 1 {
		t.Errorf("pending = %d, want the valid notification to start a pass", trigger.Pending())
	}
	if strings.Contains(e.logs.String(), `"level":"ERROR"`) {
		t.Errorf("logs: %s", e.logs.String())
	}
}

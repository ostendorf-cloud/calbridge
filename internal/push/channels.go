// SPDX-License-Identifier: Elastic-2.0

package push

import (
	"context"
	"crypto/subtle"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
)

// Channels verifies notifications against the stored channels.
type Channels struct {
	Pool *pgxpool.Pool
	// Now is the clock. The default is time.Now.
	Now func() time.Time
}

func (c *Channels) now() time.Time {
	if c.Now != nil {
		return c.Now().UTC()
	}
	return time.Now().UTC()
}

// unknownHash stands in for the hash of a channel that does not exist, so the comparison runs
// the same way for every notification.
var unknownHash = make([]byte, 32)

// Verify reports whether the notification belongs to a channel of ours: the channel exists, the
// hash of the token matches, the resource ID is the one Google gave and the channel has not
// expired. It returns the calendar and the organization of the channel then. The error is one of
// the database.
//
// Every call hashes the token and runs the lookup, so an unknown channel, a malformed ID and a
// known channel take about the same path. The hash is compared in constant time.
func (c *Channels) Verify(ctx context.Context, n Notification) (calendarID, orgID uuid.UUID, ok bool, err error) {
	// A malformed ID is looked up as the nil UUID, which no channel has.
	id, parseErr := uuid.Parse(n.ChannelID)
	if parseErr != nil {
		id = uuid.Nil
	}
	given := HashToken(n.Token)

	row, err := sqlcgen.New(c.Pool).GetPushChannel(ctx, id)
	found := err == nil && row.Provider == Google
	if err != nil && !db.IsNoRows(err) {
		return uuid.Nil, uuid.Nil, false, fmt.Errorf("look the channel up: %w", err)
	}
	stored := unknownHash
	if found {
		stored = row.TokenHash
	}
	tokenOK := subtle.ConstantTimeCompare(given, stored) == 1
	resourceOK := found && subtle.ConstantTimeCompare([]byte(n.ResourceID), []byte(row.ProviderResourceID)) == 1
	if !found || parseErr != nil || !tokenOK || !resourceOK || !row.ExpiresAt.After(c.now()) {
		return uuid.Nil, uuid.Nil, false, nil
	}
	return row.CalendarID, row.OrganizationID, true, nil
}

// maxSubscriptions is how many different subscriptions of one body are looked up. Graph sends a
// few in a batch.
const maxSubscriptions = 100

// maxSubscriptionID is the longest subscription ID that is looked up, in bytes. Graph uses UUIDs.
const maxSubscriptionID = 256

// possibleID reports whether a subscription of ours can have the ID. The database refuses a text
// with a NUL byte, and one such ID would fail the lookup of the whole body.
func possibleID(id string) bool {
	return id != "" && len(id) <= maxSubscriptionID && !strings.ContainsRune(id, 0)
}

// Match is the channel a notification of Microsoft belongs to.
type Match struct {
	// OK is false when the notification is not ours. The other fields are empty then.
	OK             bool
	ChannelID      uuid.UUID
	CalendarID     uuid.UUID
	OrganizationID uuid.UUID
}

// VerifySubscriptions reports for each notification of Microsoft whether it belongs to a
// subscription of ours: the subscription exists, the hash of the clientState matches and it has
// not expired. All of them are looked up in one query. The result has the order of ns. The error
// is one of the database.
//
// An unknown subscription is compared against a fixed hash, so it takes about the path of a known
// one. The hash is compared in constant time.
func (c *Channels) VerifySubscriptions(ctx context.Context, ns []Notification) ([]Match, error) {
	ids := []string{}
	listed := map[string]bool{}
	for _, n := range ns {
		if possibleID(n.ResourceID) && !listed[n.ResourceID] && len(ids) < maxSubscriptions {
			listed[n.ResourceID] = true
			ids = append(ids, n.ResourceID)
		}
	}
	out := make([]Match, len(ns))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := sqlcgen.New(c.Pool).ListPushChannelsOfResources(ctx, sqlcgen.ListPushChannelsOfResourcesParams{
		Provider: Microsoft, ResourceIds: ids,
	})
	if err != nil {
		return nil, fmt.Errorf("look the subscriptions up: %w", err)
	}
	known := make(map[string]sqlcgen.PushChannel, len(rows))
	for _, r := range rows {
		known[r.ProviderResourceID] = r
	}
	now := c.now()
	for i, n := range ns {
		row, found := known[n.ResourceID]
		stored := unknownHash
		if found {
			stored = row.TokenHash
		}
		tokenOK := subtle.ConstantTimeCompare(HashToken(n.Token), stored) == 1
		if found && tokenOK && row.ExpiresAt.After(now) {
			out[i] = Match{OK: true, ChannelID: row.ID, CalendarID: row.CalendarID, OrganizationID: row.OrganizationID}
		}
	}
	return out, nil
}

// MarkDue makes the keeper renew the channel of a verified notification at its next tick.
func (c *Channels) MarkDue(ctx context.Context, m Match) error {
	return db.InOrgTx(ctx, c.Pool, m.OrganizationID, func(q *sqlcgen.Queries) error {
		return q.MarkPushChannelDue(ctx, sqlcgen.MarkPushChannelDueParams{
			ID: m.ChannelID, OrganizationID: m.OrganizationID, RenewAt: c.now(),
		})
	})
}

// Remove deletes the channel of a verified notification: the provider removed the subscription,
// and the keeper makes a new one at its next tick.
func (c *Channels) Remove(ctx context.Context, m Match) error {
	return db.InOrgTx(ctx, c.Pool, m.OrganizationID, func(q *sqlcgen.Queries) error {
		return q.DeletePushChannel(ctx, sqlcgen.DeletePushChannelParams{ID: m.ChannelID, OrganizationID: m.OrganizationID})
	})
}

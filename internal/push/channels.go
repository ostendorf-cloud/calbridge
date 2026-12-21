// SPDX-License-Identifier: Elastic-2.0

package push

import (
	"context"
	"crypto/subtle"
	"fmt"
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
	found := err == nil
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

// SPDX-License-Identifier: Elastic-2.0

package syncengine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/calendar"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

// refreshMargin is how long before its expiry an access token is renewed. It is the margin of
// the poller.
const refreshMargin = 5 * time.Minute

// Connector is a provider connector the engine can read from and write to.
type Connector interface {
	connector.Authorizer
	connector.Reader
	connector.Writer
}

// scopeChecker is what a Connector may implement to say whether the scopes of a grant allow
// writing. A Connector that does not implement it is treated as able to write.
type scopeChecker interface {
	CanWrite(scopes []string) bool
}

// GrantProviders is the Providers over the credentials of the grants in the calendar store.
type GrantProviders struct {
	Credentials *calendar.Store
	// Connectors by the name stored in a grant.
	Connectors map[string]Connector
	// Now is the clock. The default is time.Now.
	Now func() time.Time
}

var _ Providers = (*GrantProviders)(nil)

func (g *GrantProviders) now() time.Time {
	if g.Now != nil {
		return g.Now().UTC()
	}
	return time.Now().UTC()
}

// Provider returns a new Provider for the grant. A provider that is not configured is
// CodeUnavailable. The credential is read at the first call. A grant whose scopes do not allow
// writing, by the CanWrite of its connector, gives a read-only provider.
func (g *GrantProviders) Provider(ctx context.Context, organizationID, grantID uuid.UUID) (Provider, error) {
	grant, err := g.Credentials.GetGrant(ctx, organizationID, grantID)
	if err != nil {
		return nil, grantError(err)
	}
	c, ok := g.Connectors[grant.Provider]
	if !ok {
		return nil, &connector.Error{Code: connector.CodeUnavailable}
	}
	readOnly := false
	if sc, ok := c.(scopeChecker); ok {
		readOnly = !sc.CanWrite(grant.Scopes)
	}
	refresh := func(ctx context.Context, stale connector.Credential) (connector.Credential, error) {
		fresh, err := g.Credentials.RefreshCredential(ctx, organizationID, grantID, stale, c.Refresh)
		return fresh, grantError(err)
	}
	return &ConnectorProvider{
		Reader: c, Writer: c, Refresh: refresh, ReadOnly: readOnly,
		Credential: func(ctx context.Context) (connector.Credential, error) {
			cred, err := g.Credentials.Credential(ctx, organizationID, grantID)
			if err != nil {
				return connector.Credential{}, grantError(err)
			}
			if cred.Expiry.After(g.now().Add(refreshMargin)) {
				return cred, nil
			}
			return refresh(ctx, cred)
		},
	}, nil
}

// grantError turns the errors of the store that mean the person has to connect again into
// CodeReauthorize, which the engine marks as needs_attention. Any other error passes on as it is.
func grantError(err error) error {
	switch {
	case errors.Is(err, calendar.ErrNotFound), errors.Is(err, calendar.ErrGrantNeedsAttention),
		errors.Is(err, calendar.ErrCredentialUnreadable):
		return &connector.Error{Code: connector.CodeReauthorize}
	case err != nil:
		return fmt.Errorf("grant credential: %w", err)
	}
	return nil
}

// SPDX-License-Identifier: Elastic-2.0

package syncengine

import (
	"context"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

// ConnectorProvider is a Provider over a connector and the credential of one grant. The
// connectors of Google and Microsoft are a Reader and a Writer.
//
// Like the poller, it asks for a new access token once when the provider rejects the one it has
// (CodeReauthorize), and repeats the call. When that fails too, the grant is gone, and the error
// is CodeReauthorize.
type ConnectorProvider struct {
	Reader connector.Reader
	Writer connector.Writer
	// Credential returns the credential of the grant.
	Credential func(ctx context.Context) (connector.Credential, error)
	// Refresh renews the credential and stores it. A nil Refresh never renews.
	Refresh func(ctx context.Context, cred connector.Credential) (connector.Credential, error)
	// ReadOnly is set for a grant without the write scope. GrantProviders sets it through the
	// CanWrite of the connector of the grant. Create, Update and Delete then end in CodeWriteNotGranted
	// without calling the Writer. ListWindow still reads.
	ReadOnly bool

	cred        connector.Credential
	loaded      bool
	beforeWrite func(context.Context) error
}

var _ Provider = (*ConnectorProvider)(nil)

// withCredential runs a call with the credential. It is not safe for use by several goroutines:
// a Provider serves one pass.
func withCredential[T any](ctx context.Context, p *ConnectorProvider, f func(connector.Credential) (T, error)) (T, error) {
	var zero T
	if !p.loaded {
		cred, err := p.Credential(ctx)
		if err != nil {
			return zero, err
		}
		p.cred, p.loaded = cred, true
	}
	v, err := f(p.cred)
	if connector.CodeOf(err) != connector.CodeReauthorize || p.Refresh == nil {
		return v, err
	}
	fresh, err := p.Refresh(ctx, p.cred)
	if err != nil {
		return zero, err
	}
	p.cred = fresh
	return f(p.cred)
}

// ListWindow reads the whole window with a full pass, without a cursor.
func (p *ConnectorProvider) ListWindow(ctx context.Context, calendarID string, now time.Time) ([]connector.Event, error) {
	changes, err := withCredential(ctx, p, func(c connector.Credential) (connector.Changes, error) {
		return p.Reader.Changes(ctx, c, calendarID, nil, now)
	})
	return changes.Events, err
}

// Create adds the copy and returns the ID of the event.
func (p *ConnectorProvider) Create(ctx context.Context, calendarID, copyID string, c connector.Copy) (string, error) {
	if p.ReadOnly {
		return "", errWriteNotGranted()
	}
	return withCredential(ctx, p, func(cred connector.Credential) (string, error) {
		if p.beforeWrite != nil {
			if err := p.beforeWrite(ctx); err != nil {
				return "", err
			}
		}
		return p.Writer.Create(ctx, cred, calendarID, copyID, c)
	})
}

// Update replaces the fields of the event.
func (p *ConnectorProvider) Update(ctx context.Context, calendarID, targetID, copyID string, c connector.Copy) error {
	if p.ReadOnly {
		return errWriteNotGranted()
	}
	_, err := withCredential(ctx, p, func(cred connector.Credential) (struct{}, error) {
		if p.beforeWrite != nil {
			if err := p.beforeWrite(ctx); err != nil {
				return struct{}{}, err
			}
		}
		return struct{}{}, p.Writer.Update(ctx, cred, calendarID, targetID, copyID, c)
	})
	return err
}

// Delete removes the event.
func (p *ConnectorProvider) Delete(ctx context.Context, calendarID, targetID string) error {
	if p.ReadOnly {
		return errWriteNotGranted()
	}
	_, err := withCredential(ctx, p, func(cred connector.Credential) (struct{}, error) {
		return struct{}{}, p.Writer.Delete(ctx, cred, calendarID, targetID)
	})
	return err
}

func errWriteNotGranted() error {
	return &connector.Error{Code: CodeWriteNotGranted}
}

// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
)

// Connections answers the routes of the connections. The contract defines them so that the web
// app can be built on the generated types. Storing and serving connections is a later task, so
// every route answers 501 not_implemented.
type Connections struct{}

// ListConnections is not implemented yet.
func (Connections) ListConnections(context.Context, gen.ListConnectionsRequestObject) (gen.ListConnectionsResponseObject, error) {
	return nil, ErrNotImplemented
}

// GetConnection is not implemented yet.
func (Connections) GetConnection(context.Context, gen.GetConnectionRequestObject) (gen.GetConnectionResponseObject, error) {
	return nil, ErrNotImplemented
}

// UpdateConnection is not implemented yet.
func (Connections) UpdateConnection(context.Context, gen.UpdateConnectionRequestObject) (gen.UpdateConnectionResponseObject, error) {
	return nil, ErrNotImplemented
}

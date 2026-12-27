// SPDX-License-Identifier: Elastic-2.0

package connection

import "github.com/ostendorf-cloud/calbridge/internal/connector"

// Connectors are the provider connectors that are configured, by the name stored in a grant.
type Connectors map[string]any

// scopeChecker is what a connector may implement to say whether the scopes of a grant allow
// writing. A connector that does not implement it is treated as able to write.
type scopeChecker interface {
	CanWrite(scopes []string) bool
}

// Writable reports whether calbridge can write copies into a calendar, so it can be the target
// of a connection: the provider is configured, the scopes of the grant allow writing and the
// role does too. At Google only the owner of a calendar writes into it (decision 0006).
func (c Connectors) Writable(provider string, scopes []string, role string) bool {
	conn, ok := c[provider]
	if !ok {
		return false
	}
	if sc, ok := conn.(scopeChecker); ok && !sc.CanWrite(scopes) {
		return false
	}
	switch connector.Role(role) {
	case connector.RoleOwner:
		return true
	case connector.RoleWriter:
		return provider != providerGoogle
	case connector.RoleReader:
	}
	return false
}

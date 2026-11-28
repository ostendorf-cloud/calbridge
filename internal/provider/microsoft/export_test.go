// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package microsoft

import "net/http"

// CachedTokens returns how many access token entries the connector holds.
// It is the one way a test sees the cache grow.
func (c *Connector) CachedTokens() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return len(c.tokens)
}

// MaxResponseBytes is the bound on a response body the connector reads.
const MaxResponseBytes = maxResponseBytes

// NewWithTransport returns a connector that uses the production HTTP client,
// its redirect policy and timeout included, over a transport the test
// supplies. Every other test replaces the whole client, which skips that
// policy.
func NewWithTransport(transport http.RoundTripper, opts ...Option) *Connector {
	return New(append([]Option{WithClient(defaultClient(transport))}, opts...)...)
}

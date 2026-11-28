// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package microsoft

// CachedTokens returns how many access token entries the connector holds.
// It is the one way a test sees the cache grow.
func (c *Connector) CachedTokens() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return len(c.tokens)
}

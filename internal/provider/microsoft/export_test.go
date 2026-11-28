// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"encoding/json"
	"net/http"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
)

// ReadEvent maps the JSON body of one Graph event onto the normalised event.
func ReadEvent(raw []byte) (provider.Event, error) {
	var g gEvent
	if err := json.Unmarshal(raw, &g); err != nil {
		return provider.Event{}, err
	}

	return g.toEvent()
}

// EventBody returns the JSON body a write of the event sends.
func EventBody(event provider.Event) ([]byte, error) {
	g, err := fromEvent(event)
	if err != nil {
		return nil, err
	}

	return json.Marshal(g)
}

// HTMLToText exposes the markup reduction.
func HTMLToText(markup string) string { return htmlToText(markup) }

// CachedTokens returns how many access token entries the connector holds.
// It is the one way a test sees the cache grow.
func (c *Connector) CachedTokens() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return len(c.tokens)
}

// IANAZoneOf exposes the Windows to IANA zone translation.
func IANAZoneOf(name string) (string, error) { return ianaZoneOf(name) }

// WindowsZoneOf exposes the IANA to Windows zone translation.
func WindowsZoneOf(zone string) (string, error) { return windowsZoneOf(zone) }

// ZoneTables returns copies of the two zone tables, so a test can walk
// every entry.
func ZoneTables() (windows, extra map[string]string) {
	windows = make(map[string]string, len(windowsZones))
	for k, v := range windowsZones {
		windows[k] = v
	}
	extra = make(map[string]string, len(alsoWindowsZone))
	for k, v := range alsoWindowsZone {
		extra[k] = v
	}

	return windows, extra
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

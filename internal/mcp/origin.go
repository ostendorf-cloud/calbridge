// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package mcp

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// normalizeOrigin reduces an origin to scheme://host[:port] in lower case.
// An origin has no path, no query, no fragment and no credentials, so a
// value that carries one is not an origin and is refused.
func normalizeOrigin(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", errors.New("not a URL")
	}

	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", errors.New("the scheme must be http or https")
	}

	if parsed.Host == "" || parsed.Hostname() == "" {
		return "", errors.New("no host")
	}

	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
		return "", errors.New("an origin is a scheme, a host and an optional port, nothing else")
	}

	return strings.ToLower(parsed.Scheme + "://" + parsed.Host), nil
}

// ParseOrigins reads a comma separated list of allowed origins. Empty
// entries are skipped. An entry that is not an origin is an error that
// names it.
func ParseOrigins(raw string) ([]string, error) {
	var origins []string

	for _, entry := range strings.Split(raw, ",") {
		if strings.TrimSpace(entry) == "" {
			continue
		}

		origin, err := normalizeOrigin(entry)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", entry, err)
		}

		origins = append(origins, origin)
	}

	return origins, nil
}

// originAllowed applies the Origin rule. A request with no Origin header is
// allowed: an MCP client is not a browser and sends none. A request that
// carries one is allowed only when every value is on the allow list, so a
// page in a browser cannot reach the endpoint unless the operator named it.
// The value "null" and anything that is not an origin are never on the list.
func (s *Server) originAllowed(header http.Header) bool {
	for _, value := range header.Values("Origin") {
		origin, err := normalizeOrigin(value)
		if err != nil {
			return false
		}

		if _, ok := s.origins[origin]; !ok {
			return false
		}
	}

	return true
}

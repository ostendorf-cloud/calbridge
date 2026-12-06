// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

/** metaName is the <meta> tag index.html carries a placeholder for;
 *  internal/httpapi's newSPAHandler substitutes its content attribute
 *  for the configured MCP_PUBLIC_URL once, at startup. */
const metaName = 'calbridge-mcp-public-url'

/** placeholder is the content the tag carries before that substitution,
 *  which is what a page served by the vite dev server sees. */
const placeholder = '__CALBRIDGE_MCP_PUBLIC_URL__'

/** mcpEndpoint reads the MCP endpoint a client connects to back out of
 *  that tag, so the token page shows the URL a deployment configured
 *  rather than one fixed at build time. Returns an empty string when the
 *  tag is missing, empty or still the placeholder, which is a deployment
 *  without a reachable MCP server; the token page then hides its MCP
 *  section rather than show an endpoint that goes nowhere. */
export function mcpEndpoint(): string {
  const content = document.querySelector(`meta[name="${metaName}"]`)?.getAttribute('content') ?? ''
  return content === placeholder ? '' : content
}

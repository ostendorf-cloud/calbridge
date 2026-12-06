// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

import { afterEach, describe, expect, it } from 'vitest'

import { mcpEndpoint } from './mcpEndpoint'

function setMeta(content: string | undefined): void {
  document.head.querySelector('meta[name="calbridge-mcp-public-url"]')?.remove()
  if (content === undefined) {
    return
  }
  const meta = document.createElement('meta')
  meta.setAttribute('name', 'calbridge-mcp-public-url')
  meta.setAttribute('content', content)
  document.head.appendChild(meta)
}

describe('mcpEndpoint', () => {
  afterEach(() => {
    setMeta(undefined)
  })

  it('reads the endpoint a deployment configured', () => {
    setMeta('https://mcp.calbridge.example.com/mcp')
    expect(mcpEndpoint()).toBe('https://mcp.calbridge.example.com/mcp')
  })

  it('reads a different configured endpoint just as well, proving the value is not hardcoded', () => {
    setMeta('https://mcp.staging.example.org/mcp')
    expect(mcpEndpoint()).toBe('https://mcp.staging.example.org/mcp')
  })

  it('returns an empty string when the tag is missing', () => {
    expect(mcpEndpoint()).toBe('')
  })

  it('returns an empty string when the tag carries no content', () => {
    setMeta('')
    expect(mcpEndpoint()).toBe('')
  })

  it('returns an empty string for the unsubstituted placeholder of the dev server', () => {
    setMeta('__CALBRIDGE_MCP_PUBLIC_URL__')
    expect(mcpEndpoint()).toBe('')
  })
})

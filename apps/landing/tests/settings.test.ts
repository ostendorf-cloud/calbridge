// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { docsLink, normalizeUrl, pageUrl, readSettings, variables } from '../shared/settings'

describe('readSettings', () => {
  it('has the public addresses as defaults', () => {
    expect(readSettings({})).toEqual({
      siteUrl: 'https://calbridge.de',
      docsUrl: 'https://docs.calbridge.de',
      repositoryUrl: 'https://github.com/ostendorf-cloud/calbridge',
      imprintUrl: '',
      privacyUrl: '',
      docsSitemap: '',
      basePath: '',
    })
  })

  it('takes every address from its variable and drops a trailing slash', () => {
    const settings = readSettings({
      [variables.siteUrl]: 'https://example.com/',
      [variables.docsUrl]: 'https://docs.example.com',
      [variables.repositoryUrl]: 'https://git.example.com/org/calbridge///',
    })
    expect(settings).toMatchObject({
      siteUrl: 'https://example.com',
      docsUrl: 'https://docs.example.com',
      repositoryUrl: 'https://git.example.com/org/calbridge',
    })
  })

  it('treats an empty variable as unset', () => {
    expect(readSettings({ [variables.docsUrl]: '  ' }).docsUrl).toBe('https://docs.calbridge.de')
  })

  it('refuses a value that is no http address and names the variable', () => {
    expect(() => readSettings({ [variables.docsUrl]: 'docs.example.com' })).toThrow(/CALBRIDGE_DOCS_URL/)
    expect(() => readSettings({ [variables.repositoryUrl]: 'ftp://example.com' })).toThrow(/http/)
  })
})

describe('legal addresses', () => {
  it('can be set to other addresses', () => {
    const settings = readSettings({
      [variables.imprintUrl]: 'https://example.com/legal/',
      [variables.privacyUrl]: 'https://example.com/data',
    })
    expect(settings).toMatchObject({
      imprintUrl: 'https://example.com/legal',
      privacyUrl: 'https://example.com/data',
    })
  })

  it('have no default: an unset or empty variable gives no link', () => {
    expect(readSettings({ [variables.imprintUrl]: '' })).toMatchObject({ imprintUrl: '', privacyUrl: '' })
  })

  it('refuses a value that is no http address', () => {
    expect(() => readSettings({ [variables.privacyUrl]: 'javascript:alert(1)' })).toThrow(
      /CALBRIDGE_PRIVACY_URL/,
    )
    expect(() => readSettings({ [variables.imprintUrl]: 'imprint' })).toThrow(/CALBRIDGE_IMPRINT_URL/)
  })
})

describe('normalizeUrl', () => {
  it('refuses a query and a fragment', () => {
    expect(() => normalizeUrl('X', 'https://example.com/?a=1')).toThrow(/query/)
    expect(() => normalizeUrl('X', 'https://example.com/#a')).toThrow(/fragment/)
  })
})

describe('docsLink', () => {
  it('has no link without a documentation address', () => {
    expect(docsLink({ ...readSettings({}), docsUrl: '' }, 'en-US')).toBeNull()
  })

  const settings = readSettings({})

  it('points English to the root of the documentation', () => {
    expect(docsLink(settings, 'en-US', '/getting-started')).toBe('https://docs.calbridge.de/getting-started')
    expect(docsLink(settings, 'en-US')).toBe('https://docs.calbridge.de')
  })

  it('points German below /de-DE', () => {
    expect(docsLink(settings, 'de-DE', '/getting-started')).toBe(
      'https://docs.calbridge.de/de-DE/getting-started',
    )
  })
})

describe('pageUrl', () => {
  it('puts the locale into the address of the page', () => {
    expect(pageUrl(readSettings({}), 'de-DE')).toBe('https://calbridge.de/de-DE')
  })

  it('adds the path of a page without a trailing slash', () => {
    expect(pageUrl(readSettings({}), 'de-DE', '/imprint')).toBe('https://calbridge.de/de-DE/imprint')
  })
})

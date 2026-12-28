// SPDX-License-Identifier: Elastic-2.0

import { browserHead } from '@calbridge/theme/browser'
import { describe, expect, it } from 'vitest'
import { buildHead, localeSitemapXml, robotsTxt, sitemapXml, structuredData } from '../shared/seo'
import { readSettings } from '../shared/settings'

const settings = readSettings({})
const input = { settings, locale: 'de-DE', title: 'Titel', description: 'Beschreibung' }

describe('buildHead', () => {
  it('names the canonical address of the locale', () => {
    const { link } = buildHead(input)
    expect(link).toContainEqual({ rel: 'canonical', href: 'https://calbridge.de/de-DE' })
  })

  it('takes the path of a page into the canonical and the alternate links, without structured data', () => {
    const { link, script } = buildHead({ ...input, path: '/imprint' })
    expect(link).toContainEqual({ rel: 'canonical', href: 'https://calbridge.de/de-DE/imprint' })
    expect(link).toContainEqual({
      rel: 'alternate',
      hreflang: 'x-default',
      href: 'https://calbridge.de/en-US/imprint',
    })
    expect(script).toEqual([])
  })

  it('lists every language and a default as alternates', () => {
    const { link } = buildHead(input)
    expect(link.filter((item) => item.rel === 'alternate')).toEqual([
      { rel: 'alternate', hreflang: 'en-US', href: 'https://calbridge.de/en-US' },
      { rel: 'alternate', hreflang: 'de-DE', href: 'https://calbridge.de/de-DE' },
      { rel: 'alternate', hreflang: 'x-default', href: 'https://calbridge.de/en-US' },
    ])
  })

  it('sets the language, the title and the Open Graph tags', () => {
    const head = buildHead(input)
    expect(head.htmlAttrs).toEqual({ lang: 'de-DE' })
    expect(head.title).toBe('Titel')
    expect(head.meta).toContainEqual({ name: 'description', content: 'Beschreibung' })
    expect(head.meta).toContainEqual({ property: 'og:locale', content: 'de_DE' })
    expect(head.meta).toContainEqual({ property: 'og:locale:alternate', content: 'en_US' })
    expect(head.meta).toContainEqual({ property: 'og:url', content: 'https://calbridge.de/de-DE' })
  })

  it('adds the picture of the preview only when there is one', () => {
    expect(buildHead(input).meta.some((item) => 'property' in item && item.property === 'og:image')).toBe(
      false,
    )
    const withImage = buildHead({
      ...input,
      image: { url: 'https://calbridge.de/a.webp', width: 1280, height: 800, alt: 'Alt' },
    })
    expect(withImage.meta).toContainEqual({ property: 'og:image', content: 'https://calbridge.de/a.webp' })
    expect(withImage.meta).toContainEqual({ name: 'twitter:card', content: 'summary_large_image' })
  })
})

describe('structured data', () => {
  const image = { url: 'https://calbridge.de/og/og-de-DE.png', width: 1200, height: 630, alt: 'Alt' }

  it('is one data block with the site and the software, with absolute addresses', () => {
    const { script } = buildHead({ ...input, image })
    expect(script).toHaveLength(1)
    expect(script[0]!.type).toBe('application/ld+json')
    const data = JSON.parse(script[0]!.innerHTML)
    expect(data['@context']).toBe('https://schema.org')
    const [site, software] = data['@graph']
    expect(site).toMatchObject({
      '@type': 'WebSite',
      name: 'Calbridge',
      url: 'https://calbridge.de/de-DE',
      inLanguage: 'de-DE',
    })
    expect(software).toMatchObject({
      '@type': ['SoftwareApplication', 'SoftwareSourceCode'],
      name: 'Calbridge',
      license: 'https://github.com/ostendorf-cloud/calbridge/blob/main/LICENSE',
      codeRepository: 'https://github.com/ostendorf-cloud/calbridge',
      description: 'Beschreibung',
      url: 'https://calbridge.de/de-DE',
      image: image.url,
    })
  })

  it('has one identifier for each language, so two languages are no one entity with two addresses', () => {
    const ids = (locale: string) =>
      (JSON.parse(structuredData({ ...input, locale }))['@graph'] as { '@id': string; url: string }[]).map(
        (item) => [item['@id'], item.url],
      )
    const [english, german] = [ids('en-US'), ids('de-DE')]
    for (const [index, [id, url]] of english.entries()) {
      expect(id).toContain(url)
      expect(german[index]![0]).not.toBe(id)
    }
  })

  it('names no organization and no rating', () => {
    expect(structuredData(input)).not.toMatch(/Organization|aggregateRating|review/)
  })

  it('follows the base path of the site', () => {
    const below = readSettings({ CALBRIDGE_LANDING_URL: 'https://example.com/site' })
    expect(structuredData({ ...input, settings: below })).toContain('"url":"https://example.com/site/de-DE"')
  })

  it('cannot end the script element', () => {
    const text = structuredData({ ...input, description: 'a </script><b>' })
    expect(text).not.toContain('<')
    expect(JSON.parse(text)['@graph'][1].description).toBe('a </script><b>')
  })
})

describe('robotsTxt and sitemapXml', () => {
  it('points robots.txt to the sitemap of the site', () => {
    expect(robotsTxt(settings)).toContain('Sitemap: https://calbridge.de/sitemap.xml')
  })

  it('disallows nothing, so the noindex of the app is seen, and names the documentation sitemap when set', () => {
    expect(robotsTxt(settings)).not.toContain('Disallow')
    expect(robotsTxt(settings)).not.toContain('docs')
    const shared = readSettings({ CALBRIDGE_DOCS_SITEMAP: 'https://docs.calbridge.de/sitemap_index.xml' })
    const text = robotsTxt(shared)
    expect(text).not.toContain('Disallow')
    expect(text).toContain('Sitemap: https://docs.calbridge.de/sitemap_index.xml\n')
  })

  it('lists one sitemap for each locale in the index', () => {
    const xml = sitemapXml(settings)
    expect(xml).toContain('<sitemap>')
    expect(xml).toContain('<loc>https://calbridge.de/sitemap-en-US.xml</loc>')
    expect(xml).toContain('<loc>https://calbridge.de/sitemap-de-DE.xml</loc>')
  })

  it('lists the start page and the legal pages of a locale with their alternates', () => {
    const xml = localeSitemapXml(settings, 'de-DE')
    expect(xml.split('<url>')).toHaveLength(4)
    for (const path of ['', '/imprint', '/privacy']) {
      expect(xml).toContain(`<loc>https://calbridge.de/de-DE${path}</loc>`)
      expect(xml).toContain(`hreflang="x-default" href="https://calbridge.de/en-US${path}"`)
    }
  })

  it('follows another address of the site', () => {
    const other = readSettings({ CALBRIDGE_LANDING_URL: 'https://example.com' })
    expect(localeSitemapXml(other, 'en-US')).toContain('<loc>https://example.com/en-US</loc>')
  })
})

describe('the browser head', () => {
  it('keeps the deployment prefix and omits the install manifest on public pages', () => {
    const head = browserHead('/site/', 'dark')
    expect(head.link.map((item) => item.href)).toEqual([
      '/site/favicon.svg',
      '/site/apple-touch-icon-dark.png',
    ])
    expect(browserHead('/site/', undefined, true).link.at(-1)?.href).toBe('/site/manifest.json')
    expect(browserHead('/site/').meta).toHaveLength(2)
  })
})

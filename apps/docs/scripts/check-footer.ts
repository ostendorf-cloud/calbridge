// SPDX-License-Identifier: Elastic-2.0

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { legalUrls } from '../site.ts'

const value = process.env.VERSION?.trim() || 'dev'
for (const [prefix, build, legal] of [
  ['', 'Development build dev', 'Legal'],
  ['de-DE/', 'Entwicklungsstand dev', 'Rechtliches'],
]) {
  const page = new URL(
    `../.output/public/${prefix}getting-started/what-calbridge-does/index.html`,
    import.meta.url,
  )
  const html = readFileSync(page, 'utf8')
  const base = (process.env.NUXT_APP_BASE_URL ?? '').replace(/\/+$/, '')
  for (const [rel, file] of [
    ['icon', 'favicon.svg'],
    ['apple-touch-icon', 'apple-touch-icon.png'],
  ]) {
    const tags = html.match(new RegExp(`<link [^>]*rel="${rel}"[^>]*>`, 'g'))
    assert.equal(tags?.length, 1, page.pathname)
    assert(tags?.[0].includes(`href="${base}/${file}"`))
    assert.deepEqual(
      readFileSync(new URL('../.output/public/' + file, import.meta.url)),
      readFileSync(new URL('../public/' + file, import.meta.url)),
    )
  }
  assert.equal(html.match(/<meta [^>]*name="theme-color"/g)?.length, 2)
  assert(!html.includes('rel="manifest"'))
  const footer = html.match(/<footer\b[^>]*>(.*?)<\/footer>/s)?.[1]
  assert(footer, `Missing footer in ${page.pathname}`)
  const row = footer.match(/<nav\b[^>]*>(.*?)<\/nav>/s)?.[0]
  assert(row && row.includes(`aria-label="${legal}"`), `Missing legal row in ${page.pathname}`)
  const links = Object.values(legalUrls).filter(Boolean)
  if (value === 'dev') {
    assert(row.includes(`<span class="sr-only">${build}</span>`))
    assert(row.includes('<span aria-hidden="true">dev</span>'))
  } else {
    links.push(`https://github.com/ostendorf-cloud/calbridge/releases/tag/v${value}`)
    assert(row.includes(`<span aria-hidden="true">v${value}</span>`))
  }
  assert.deepEqual(
    Array.from(row.matchAll(/<a\b[^>]* href="([^"]*)"/g), (match) => match[1]),
    links,
  )
}

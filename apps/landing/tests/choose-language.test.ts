// SPDX-License-Identifier: Elastic-2.0

import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import { describe, expect, it } from 'vitest'

// The script of the root page (public/choose-language.js) runs in the browser. This runs it with a
// small stand-in for the browser and reads where it sends the visitor.
const script = readFileSync(new URL('../public/choose-language.js', import.meta.url), 'utf8')

function choose(options: { cookie?: string; languages?: string[]; base?: string }): string {
  let target = ''
  const base = options.base ?? ''
  runInNewContext(script, {
    document: {
      cookie: options.cookie ?? '',
      currentScript: { src: `https://calbridge.de${base}/choose-language.js` },
    },
    navigator: { languages: options.languages ?? [], language: options.languages?.[0] ?? '' },
    window: { location: { search: '', hash: '', replace: (address: string) => (target = address) } },
    URL,
    decodeURIComponent,
    String,
  })
  return target
}

describe('the root page', () => {
  it('sends a browser in German to the German page', () => {
    expect(choose({ languages: ['de-AT', 'en'] })).toBe('/de-DE')
  })

  it('sends a browser in another language to English', () => {
    expect(choose({ languages: ['fr-FR'] })).toBe('/en-US')
    expect(choose({})).toBe('/en-US')
  })

  it('prefers the stored choice to the language of the browser', () => {
    expect(choose({ cookie: 'a=b; calbridge_locale=en-US', languages: ['de-DE'] })).toBe('/en-US')
    expect(choose({ cookie: 'calbridge_locale=de-DE', languages: ['en-US'] })).toBe('/de-DE')
  })

  it('ignores a stored choice that is no language of the site', () => {
    expect(choose({ cookie: 'calbridge_locale=fr-FR', languages: ['de-DE'] })).toBe('/de-DE')
  })

  it('keeps the base path of the site', () => {
    expect(choose({ base: '/site', languages: ['de-DE'] })).toBe('/site/de-DE')
  })
})

// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { chooseLocale, fromApiLocale, isAppLocale, localeOfPath, toApiLocale } from '../app/utils/locale'

describe('the locale mapping', () => {
  it('maps the locales of the app to the languages of the API and back', () => {
    expect(toApiLocale('en-US')).toBe('en')
    expect(toApiLocale('de-DE')).toBe('de')
    expect(fromApiLocale('en')).toBe('en-US')
    expect(fromApiLocale('de')).toBe('de-DE')
  })

  it('knows its locales', () => {
    expect(isAppLocale('de-DE')).toBe(true)
    expect(isAppLocale('de')).toBe(false)
    expect(isAppLocale(null)).toBe(false)
  })

  it('chooses the stored locale, then the browser, then the default', () => {
    expect(chooseLocale('de-DE', ['en-US'])).toBe('de-DE')
    expect(chooseLocale('fr-FR', ['de-AT'])).toBe('de-DE')
    expect(chooseLocale(null, ['fr-FR', 'en-GB'])).toBe('en-US')
    expect(chooseLocale(null, ['fr-FR'])).toBe('en-US')
    expect(chooseLocale(null, [])).toBe('en-US')
  })

  it('reads the locale of a path', () => {
    expect(localeOfPath('/de-DE/invite')).toBe('de-DE')
    expect(localeOfPath('/en-US')).toBe('en-US')
    expect(localeOfPath('/invite')).toBeNull()
    expect(localeOfPath('/')).toBeNull()
  })
})

// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

import { createGovueI18n } from '@ostendorf-cloud/govue'
import { createI18n } from 'vue-i18n'

import de from './locales/de.json'
import en from './locales/en.json'

/** The only two locales this shell serves. German is the source of truth:
 *  calbridge's public face lives on calbridge.de. */
export const SUPPORTED_LOCALES = ['de', 'en'] as const
export type Locale = (typeof SUPPORTED_LOCALES)[number]
export const DEFAULT_LOCALE: Locale = 'de'

export function isLocale(value: string): value is Locale {
  return (SUPPORTED_LOCALES as readonly string[]).includes(value)
}

/** detectPreferredLocale picks English when it is the visitor's highest
 *  weighted browser language, German otherwise. */
export function detectPreferredLocale(languages: readonly string[]): Locale {
  const primary = languages[0]?.split('-')[0]?.toLowerCase()
  return primary === 'en' ? 'en' : DEFAULT_LOCALE
}

/** localeStorageKey is where a chosen locale persists across visits.
 *  Nothing writes it yet: a later issue's locale toggle is the first
 *  writer, and reading it already here means that toggle needs no
 *  change to main.ts's own startup order once it lands. */
const localeStorageKey = 'calbridge-locale'

/** readStoredLocale reads a previously chosen locale back out of storage,
 *  or undefined when none was stored, the key held something other than
 *  a supported locale, or storage itself is unreachable (a private
 *  window, cleared site data, or storage blocked outright). */
export function readStoredLocale(
  storage: Pick<Storage, 'getItem'> = localStorage,
): Locale | undefined {
  try {
    const stored = storage.getItem(localeStorageKey)
    return stored && isLocale(stored) ? stored : undefined
  } catch {
    return undefined
  }
}

/** createAppI18n builds one vue-i18n instance. English falls back to
 *  German for any key not yet translated, rather than showing the raw
 *  key: fallbackLocale is what gives that for free, since German is
 *  authored as the complete set of messages. */
export function createAppI18n(locale: Locale = DEFAULT_LOCALE) {
  return createI18n({
    legacy: false,
    locale,
    fallbackLocale: DEFAULT_LOCALE,
    missingWarn: true,
    fallbackWarn: false,
    messages: { de, en },
  })
}

/** createAppGovue hands the app's own vue-i18n instance to govue's language
 *  layer, which keeps the locale the app resolved (detect is off), so the
 *  footer's legal links read in that language. govue labels the terms link
 *  "AGB", the German word for the general terms of a seller. calbridge sells
 *  nothing, so the footer says what the page is called on the landing site. */
export function createAppGovue(i18n: ReturnType<typeof createAppI18n>) {
  return createGovueI18n({
    i18n,
    detect: false,
    messages: {
      de: { govue: { legal: { link: { terms: de.footer.termsLink } } } },
      en: { govue: { legal: { link: { terms: en.footer.termsLink } } } },
    },
  })
}

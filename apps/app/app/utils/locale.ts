// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@calbridge/api-client'

/** The locales of the app, with the full tag as the code and in the path. */
export const appLocales = ['en-US', 'de-DE'] as const
export type AppLocale = (typeof appLocales)[number]
export const defaultLocale: AppLocale = 'en-US'

export type ApiLocale = Schemas['Locale']

/** The language of the API (`en`, `de`) for a locale of the app. */
export function toApiLocale(locale: string): ApiLocale {
  return locale === 'de-DE' ? 'de' : 'en'
}

/** The locale of the app for a language of the API. */
export function fromApiLocale(locale: string): AppLocale {
  return locale === 'de' ? 'de-DE' : 'en-US'
}

export function isAppLocale(value: unknown): value is AppLocale {
  return typeof value === 'string' && (appLocales as readonly string[]).includes(value)
}

/** The locale for a first visit: the stored choice, then the browser language, then the default. */
export function chooseLocale(stored: string | null, browser: readonly string[]): AppLocale {
  if (isAppLocale(stored)) return stored
  for (const tag of browser) {
    if (tag.toLowerCase().startsWith('de')) return 'de-DE'
    if (tag.toLowerCase().startsWith('en')) return 'en-US'
  }
  return defaultLocale
}

/** The locale a path starts with (`/de-DE/invite` is `de-DE`), or `null` for a path without one. */
export function localeOfPath(path: string): AppLocale | null {
  const first = path.split('/')[1]
  return isAppLocale(first) ? first : null
}

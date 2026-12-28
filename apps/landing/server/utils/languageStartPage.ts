// SPDX-License-Identifier: Elastic-2.0

import type { H3Event } from 'h3'
import colors from '@calbridge/theme/colors.json'
import { startPage } from '#ui/start-page'
import { defaultLocale, type Settings } from '../../shared/settings'

/**
 * The page at an address without a language, such as / or /imprint. It is written once at build
 * time: the prerender renders the route into an index.html. No server runs.
 */
export function languageStartPage(event: H3Event, title: string, path = ''): string {
  setHeader(event, 'Content-Type', 'text/html; charset=utf-8')
  const settings = useRuntimeConfig(event).public as unknown as Settings
  const html = startPage({
    locales: [
      { code: 'en-US', name: 'English' },
      { code: 'de-DE', name: 'Deutsch' },
    ],
    defaultLocale,
    title,
    path,
    base: settings.basePath,
    siteUrl: settings.siteUrl,
    icon: `${settings.basePath}/favicon.svg`,
  })
  // The selector has no Nuxt runtime to resolve the system preference.
  const themes = Object.entries(colors).map(
    ([scheme, color]) =>
      `<meta name="theme-color" media="(prefers-color-scheme: ${scheme})" content="${color}">`,
  )
  return html.replace(
    '</head>',
    [
      ...themes,
      '<link rel="apple-touch-icon" href="' + encodeURI(settings.basePath) + '/apple-touch-icon.png">',
      '</head>',
    ].join('\n'),
  )
}

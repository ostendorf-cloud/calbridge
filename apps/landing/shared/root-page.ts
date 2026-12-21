// SPDX-License-Identifier: Elastic-2.0

import { defaultLocale, pageUrl, type Settings } from './settings'

// The page at the root address. Every page of the site lives under a locale, so the root only
// sends a visitor on: a script reads the stored choice and the language of the browser, and
// a link for each language works without a script. It is written once at build time.
// The script is a file of its own (public/choose-language.js), so the page has no inline code.

const languages = [
  { code: 'en-US', name: 'English' },
  { code: 'de-DE', name: 'Deutsch' },
] as const

export function rootPage(settings: Settings): string {
  const alternates = [
    ...languages.map(
      (language) =>
        `    <link rel="alternate" hreflang="${language.code}" href="${pageUrl(settings, language.code)}">`,
    ),
    `    <link rel="alternate" hreflang="x-default" href="${pageUrl(settings, defaultLocale)}">`,
  ].join('\n')
  const links = languages
    .map(
      (language) =>
        `        <li><a href="${settings.basePath}/${language.code}" lang="${language.code}">${language.name}</a></li>`,
    )
    .join('\n')
  return `<!doctype html>
<html lang="${defaultLocale}">
  <head>
    <meta charset="utf-8">
    <meta name="viewport" content="width=device-width, initial-scale=1">
    <title>calbridge</title>
    <meta name="robots" content="noindex, follow">
    <link rel="icon" type="image/svg+xml" href="${settings.basePath}/favicon.svg">
    <link rel="stylesheet" href="${settings.basePath}/root.css">
${alternates}
    <script src="${settings.basePath}/choose-language.js"></script>
  </head>
  <body>
    <main>
      <h1>calbridge</h1>
      <ul>
${links}
      </ul>
    </main>
  </body>
</html>
`
}

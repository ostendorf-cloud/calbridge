// SPDX-License-Identifier: Elastic-2.0

import { legalUrls, siteUrl } from './site'

// The base path of the site, without a trailing slash. The theme writes the address of the logo as
// it finds it, so the address carries the base path. The image build sets a placeholder for it,
// which the file server replaces when it starts. The favicon link uses it too.
const basePath = (process.env.NUXT_APP_BASE_URL ?? '').replace(/\/+$/, '')

// The documentation site of calbridge. It extends the duxt layer and the layer of the API
// reference, and reads its pages from the docs folder at the root of the repository.
export default defineNuxtConfig({
  appConfig: {
    duxt: { logo: { src: `${basePath}/wordmark.svg`, srcDark: `${basePath}/wordmark-dark.svg` } },
  },

  compatibilityDate: '2026-12-01',
  extends: ['@kirchdev/duxt', '@kirchdev/duxt-api-reference', '@ostendorf-cloud/ui'],
  modules: ['@nuxt/eslint'],
  devtools: { enabled: false },
  telemetry: false,

  // The brand tokens, loaded after the layer.
  css: ['@calbridge/theme/tokens.css'],
  ogImage: { security: { renderTimeout: 120_000 } },

  devServer: {
    host: '127.0.0.1',
    port: 3100,
  },

  // The robots module answers /robots.txt at run time only. The image has no server, so the build
  // writes the file. It names the sitemap of the site. static-server compresses nothing when a
  // request arrives, so the build also writes .gz and .br files next to its text files.
  nitro: { compressPublicAssets: true, prerender: { routes: ['/robots.txt'] } },

  // The public settings of the page. The legal links are placeholders in the image build, and the
  // file server writes the addresses into the HTML (see app/plugins/legal-links.ts).
  runtimeConfig: { public: { appVersion: process.env.VERSION?.trim() || 'dev', legal: legalUrls } },

  // The origin of the site: canonical links, hreflang, the sitemap and llms.txt need it.
  i18n: {
    locales: [
      { code: 'en-US', language: 'en-US', name: 'English (US)', file: 'en-US.json' },
      { code: 'de-DE', language: 'de-DE', name: 'Deutsch', file: 'de-DE.json' },
    ],
    defaultLocale: 'en-US',
    baseUrl: siteUrl,
    detectBrowserLanguage: { fallbackLocale: 'en-US' },
  },

  // Icons come from the bundle of the site, never from the Iconify API. The layer names the
  // icons of its own components, and this one is chosen at run time by the language menu.
  icon: {
    // Never fall back to the Iconify API: an icon that is not in the bundle stays empty.
    fallbackToApi: false,
    // The server renders the icons into the pages. The browser uses the bundle only.
    provider: { server: 'server', client: 'none' },
    clientBundle: { icons: ['lucide:globe'] },
  },

  app: {
    head: {
      link: [{ rel: 'icon', type: 'image/svg+xml', href: `${basePath}/favicon.svg` }],
    },
  },
})

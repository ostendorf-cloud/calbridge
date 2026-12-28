// SPDX-License-Identifier: Elastic-2.0

import { defaultLocale, readSettings } from './shared/settings'

// The addresses are build-time settings, read in one place: shared/settings.ts.
const settings = readSettings(process.env)
// The landing page of calbridge. A static site: every page is rendered to HTML at build time.
export default defineNuxtConfig({
  compatibilityDate: '2026-12-01',
  devtools: { enabled: false },
  telemetry: false,

  // The shared UI library, the same version as the web app.
  extends: ['@ostendorf-cloud/ui'],

  modules: ['@nuxt/eslint', '@nuxtjs/i18n'],

  // The tokens of the product, loaded after the layer. They override the defaults of the library.
  css: ['@calbridge/theme/tokens.css', '~/assets/css/landing.css'],

  typescript: { strict: true, typeCheck: false },

  devServer: { host: '127.0.0.1', port: 3200 },

  runtimeConfig: { public: { appVersion: process.env.VERSION?.trim() || 'dev', ...settings } },

  nitro: {
    // static-server compresses nothing when a request arrives, so the build writes .gz and .br files.
    compressPublicAssets: true,
    prerender: {
      // The pages that lead to a language, the legal pages, the files for search engines and the
      // page for an unknown address.
      routes: [
        '/index.html',
        '/imprint/index.html',
        '/privacy/index.html',
        // The footer holds placeholders in the build of the image, so the crawler does not find these.
        '/en-US/imprint',
        '/de-DE/imprint',
        '/en-US/privacy',
        '/de-DE/privacy',
        '/en-US',
        '/de-DE',
        '/robots.txt',
        '/sitemap.xml',
        '/sitemap-en-US.xml',
        '/sitemap-de-DE.xml',
        '/404.html',
      ],
      failOnError: true,
    },
  },

  app: {
    head: {
      meta: [{ name: 'viewport', content: 'width=device-width, initial-scale=1' }],
    },
  },

  i18n: {
    strategy: 'prefix',
    defaultLocale,
    baseUrl: settings.siteUrl,
    locales: [
      { code: 'en-US', language: 'en-US', name: 'English', files: ['brand.ts', 'en-US.json'] },
      { code: 'de-DE', language: 'de-DE', name: 'Deutsch', files: ['brand.ts', 'de-DE.json'] },
    ],
    // The module sets no cookie and redirects nothing. The start page of each address without a
    // language picks one, and the header stores the choice.
    detectBrowserLanguage: false,
  },
})

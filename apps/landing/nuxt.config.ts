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
  css: ['~/assets/css/landing.css'],

  typescript: { strict: true, typeCheck: false },

  devServer: { host: '127.0.0.1', port: 3200 },

  runtimeConfig: { public: { ...settings } },

  nitro: {
    // static-server compresses nothing when a request arrives, so the build writes .gz and .br files.
    compressPublicAssets: true,
    prerender: {
      // The root page that leads to a language, the two files for search engines and the page for
      // an unknown address. The pages of the languages are found through their links.
      routes: [
        '/index.html',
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
      { code: 'en-US', language: 'en-US', name: 'English', file: 'en-US.json' },
      { code: 'de-DE', language: 'de-DE', name: 'Deutsch', file: 'de-DE.json' },
    ],
    // First visit: the path, then the stored choice, then the browser, then the default.
    detectBrowserLanguage: {
      useCookie: true,
      cookieKey: 'calbridge_locale',
      cookieSecure: !import.meta.dev,
      redirectOn: 'root',
      alwaysRedirect: false,
      fallbackLocale: defaultLocale,
    },
  },
})

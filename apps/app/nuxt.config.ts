// SPDX-License-Identifier: Elastic-2.0

import { browserHead } from '@calbridge/theme/browser'

const shell = browserHead((process.env.NUXT_APP_BASE_URL ?? '').replace(/\/*$/, '/'), undefined, true)

export default defineNuxtConfig({
  compatibilityDate: '2026-12-01',
  ssr: false,
  devtools: { enabled: false },
  telemetry: false,

  // The shared UI library.
  extends: ['@ostendorf-cloud/ui'],
  runtimeConfig: { public: { appVersion: process.env.VERSION?.trim() || 'dev' } },

  modules: ['@nuxt/eslint', '@nuxtjs/i18n', '@pinia/nuxt'],

  // The tokens of the app, loaded after the layer. They override the defaults of the library.
  // The stylesheet of the toasts. The library should bring it with its toaster.
  css: ['vue-sonner/style.css', '@calbridge/theme/tokens.css'],

  typescript: {
    strict: true,
    typeCheck: false,
  },

  devServer: {
    host: 'localhost',
    port: 3000,
  },

  // static-server compresses nothing when a request arrives. The build writes .gz and .br files
  // next to its text files, and the server serves them to a client that accepts them.
  nitro: {
    compressPublicAssets: true,
    prerender: {
      routes: ['/account/return', '/sign-in/return', '/account-mail', '/invite', '/shares/accept'],
    },
    devProxy: {
      '/auth': { target: 'http://localhost:8080/auth' },
      '/v1': { target: 'http://localhost:8080/v1' },
    },
  },

  // The API address is not part of the build. The app loads /config.json at start.
  app: {
    head: {
      htmlAttrs: { lang: 'en-US' },
      link: shell.link,
      meta: [
        ...shell.meta,
        { name: 'viewport', content: 'width=device-width, initial-scale=1' },
        // The app is behind a sign-in. Every page tells search engines to leave it out. The
        // server (static-server) sends the same as a header.
        { name: 'robots', content: 'noindex, nofollow' },
      ],
    },
  },

  i18n: {
    strategy: 'prefix',
    defaultLocale: 'en-US',
    locales: [
      { code: 'en-US', language: 'en-US', name: 'English', files: ['brand.ts', 'en-US.json'] },
      { code: 'de-DE', language: 'de-DE', name: 'Deutsch', files: ['brand.ts', 'de-DE.json'] },
    ],
    // No cookie for the language. A choice of the language lives in localStorage, under the key of #ui/locale.
    detectBrowserLanguage: false,
  },
})

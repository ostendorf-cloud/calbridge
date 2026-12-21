// SPDX-License-Identifier: Elastic-2.0

// The choice of the language lives in localStorage. The app sets no cookie.
export const localeStorageKey = 'calbridge_locale'

export default defineNuxtPlugin({
  name: 'calbridge-locale',
  setup(nuxtApp) {
    watch(nuxtApp.$i18n.locale, (code) => {
      try {
        localStorage.setItem(localeStorageKey, code)
      } catch {
        // A browser without storage keeps the choice for this visit only.
      }
    })
  },
})

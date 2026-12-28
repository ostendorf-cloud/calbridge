// SPDX-License-Identifier: Elastic-2.0

// The locale changes before the destination page has loaded its payload.
// Refresh Duxt's tree once the new page owns the navigation data, or a return
// to an earlier article can leave the previous language's titles in place.
export default defineNuxtPlugin((nuxt) => {
  nuxt.hook('i18n:localeSwitched', () => {
    nuxt.hooks.hookOnce('page:finish', async () => {
      const keys = Object.keys(nuxt.payload.data).filter((key) => key.startsWith('duxt-navigation-'))
      await nuxt.runWithContext(() => refreshNuxtData(keys))
    })
  })
})

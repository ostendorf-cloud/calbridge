// SPDX-License-Identifier: Elastic-2.0

// After visiting another article, Duxt can reuse the previous language's titles
// on the way back. Let its collection watchers settle before refreshing the tree.
export default defineNuxtPlugin((nuxt) => {
  nuxt.hook('i18n:localeSwitched', async () => {
    await nextTick()
    const keys = Object.keys(nuxt.payload.data).filter((key) => key.startsWith('duxt-navigation-'))
    await nuxt.runWithContext(() => refreshNuxtData(keys))
  })
})

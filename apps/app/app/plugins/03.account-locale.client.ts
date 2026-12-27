// SPDX-License-Identifier: Elastic-2.0

import { storeLocale } from '#ui/locale'

// After a sign-in the app switches to the language of the account, once.
export default defineNuxtPlugin({
  name: 'calbridge-account-locale',
  dependsOn: ['pinia'],
  setup(nuxtApp) {
    nuxtApp.hook('app:mounted', async () => {
      let marked: boolean
      try {
        marked = sessionStorage.getItem(signedInMarker) !== null
        if (marked) sessionStorage.removeItem(signedInMarker)
      } catch {
        marked = false
      }
      if (!marked) return
      const account = await useSessionStore().load()
      if (!account) return
      const wanted = fromApiLocale(account.locale)
      // The language of the account counts as the choice of the person, also when it is shown already.
      storeLocale(wanted)
      const { $i18n, $router } = nuxtApp
      if ($i18n.locale.value === wanted) return
      const path = $router.currentRoute.value.fullPath
      const target = path.replace(new RegExp(`^/${$i18n.locale.value}(?=/|$)`), `/${wanted}`)
      await $i18n.setLocale(wanted)
      await navigateTo(target, { replace: true })
    })
  },
})

<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { browserHead } from '@calbridge/theme/browser'

const { locale, t } = useI18n()

useHead({
  htmlAttrs: { lang: locale },
  titleTemplate: (title) => (title ? `${title} - ${t('app.name')}` : t('app.name')),
})

const mode = useColorMode()
const base = useRuntimeConfig().app.baseURL
useHead(() => browserHead(base, mode.unknown ? undefined : mode.value, true))
</script>

<template>
  <NuxtRouteAnnouncer />
  <NuxtLayout>
    <NuxtPage />
  </NuxtLayout>
</template>

<style>
/* The app focuses the main heading after a navigation. No control, so it shows no focus frame. */
main h1[tabindex='-1'] {
  outline: none;
}
</style>

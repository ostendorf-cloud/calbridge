<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
const { locale, t } = useI18n()

useHead({
  htmlAttrs: { lang: locale },
  titleTemplate: (title) => (title ? `${title} - ${t('app.name')}` : t('app.name')),
  // The base path comes from the runtime config: the image builds with a placeholder and runs under a path.
  link: [{ rel: 'icon', type: 'image/svg+xml', href: `${useRuntimeConfig().app.baseURL}favicon.svg` }],
})
</script>

<template>
  <NuxtRouteAnnouncer />
  <NuxtLayout>
    <NuxtPage />
  </NuxtLayout>
</template>

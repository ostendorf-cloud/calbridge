<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// Sets data-theme-preference on the html element from the stored choice, before the first paint:
// the color mode control shows the right icon in the prerendered page. It is a file of its own,
// so the page needs no inline script for it.
//
// The files of the site are named with the base path of the running site. The base path is a
// setting of the page and not of the bundle: static-server writes it into the HTML only.
const base = useRuntimeConfig().app.baseURL
useHead({
  script: [{ src: `${base}theme-preference.js` }],
  link: [{ rel: 'icon', type: 'image/svg+xml', href: `${base}favicon.svg` }],
})
</script>

<template>
  <NuxtRouteAnnouncer />
  <NuxtLayout>
    <NuxtPage />
  </NuxtLayout>
</template>

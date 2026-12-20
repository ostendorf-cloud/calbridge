<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The product has its own landing page, so the root of the documentation leads straight to the
// first page of Getting started, in the language of the route. This page replaces the landing
// page of the duxt layer (Nuxt's layer override). In the static export the redirect becomes a
// prerendered page with a meta refresh and a link, which needs no script.
const localeLink = useDuxtLink()

await navigateTo(localeLink('/getting-started/what-calbridge-does'), { redirectCode: 301 })
</script>

<template>
  <div />
</template>

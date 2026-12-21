<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The address without a locale. The middleware 00.locale.global.ts sends the person to the
// page with the locale, and keeps the fragment. The route exists so that i18n leaves it alone.
definePageMeta({
  path: '/settings/identities',
  name: 'unprefixed-settings-identities',
  i18n: false,
  layout: 'blank',
})
</script>

<template>
  <div />
</template>

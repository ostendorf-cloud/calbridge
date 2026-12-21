<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The address without a locale. The API ends a connect of a calendar account here, with
// `?connected=<provider>` or `?connect_error=<code>`. The middleware 00.locale.global.ts sends the
// person to the page with the locale and keeps the query. The route exists so that i18n leaves it alone.
definePageMeta({
  path: '/calendars',
  name: 'unprefixed-calendars',
  i18n: false,
  layout: 'blank',
})
</script>

<template>
  <div />
</template>

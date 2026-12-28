<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { browserHead } from '@calbridge/theme/browser'

const mode = useColorMode()
const base = useRuntimeConfig().app.baseURL
useHead(() => browserHead(base, mode.unknown ? undefined : mode.value))
</script>

<template>
  <NuxtRouteAnnouncer />
  <NuxtLayout>
    <NuxtPage />
  </NuxtLayout>
</template>

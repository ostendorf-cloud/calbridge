<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The logo of a provider on its tile.
withDefaults(defineProps<{ provider: string; small?: boolean }>(), { small: false })
</script>

<template>
  <span
    class="grid shrink-0 place-items-center rounded-lg bg-secondary"
    :class="small ? 'size-8.5 [&_img]:size-4.5' : 'size-11 [&_img]:size-6'"
    aria-hidden="true"
  >
    <CustomProviderLogo :kind="provider" />
  </span>
</template>

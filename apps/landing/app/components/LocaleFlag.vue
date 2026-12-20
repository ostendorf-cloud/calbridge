<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// A small flag for a locale, as inline SVG: an emoji flag shows as two letters on some platforms. The flag
// is decoration. The name of the language sits next to it, so it is hidden from assistive technology.
defineProps<{ code: string }>()
</script>

<template>
  <svg
    class="h-3.5 w-5 shrink-0 rounded-[2px]"
    viewBox="0 0 20 14"
    width="20"
    height="14"
    aria-hidden="true"
    focusable="false"
  >
    <template v-if="code === 'de-DE'">
      <rect width="20" height="14.01" fill="#000000" />
      <rect y="4.67" width="20" height="9.34" fill="#dd0000" />
      <rect y="9.34" width="20" height="4.67" fill="#ffce00" />
    </template>
    <template v-else-if="code === 'en-US'">
      <rect width="20" height="14" fill="#ffffff" />
      <path
        d="M0 .54h20M0 2.69h20M0 4.85h20M0 7h20M0 9.15h20M0 11.31h20M0 13.46h20"
        stroke="#b22234"
        stroke-width="1.08"
      />
      <rect width="8.4" height="7.54" fill="#3c3b6e" />
    </template>
    <template v-else>
      <rect width="20" height="14" fill="#8b949e" />
    </template>
  </svg>
</template>

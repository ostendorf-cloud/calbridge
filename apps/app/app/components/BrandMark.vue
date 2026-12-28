<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { calendarPath, strokeWidth } from '@calbridge/theme/mark'
</script>

<template>
  <svg
    viewBox="0 0 24 24"
    class="size-5 shrink-0 text-primary"
    fill="none"
    stroke="currentColor"
    :stroke-width="strokeWidth"
    stroke-linecap="round"
    stroke-linejoin="round"
    aria-hidden="true"
    focusable="false"
  >
    <path :d="calendarPath" />
  </svg>
</template>

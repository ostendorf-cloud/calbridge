<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The color of a calendar. It comes from the provider, so it is data and no token.
const props = defineProps<{ color?: string | null }>()
const color = computed(() => calendarColor(props.color ?? ''))
</script>

<template>
  <span
    class="inline-block size-2.25 shrink-0 rounded-full"
    :class="color ? undefined : 'border bg-muted'"
    :style="color ? { backgroundColor: color } : undefined"
    aria-hidden="true"
  />
</template>

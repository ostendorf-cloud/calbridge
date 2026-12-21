<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleCheck, CirclePause, Hourglass, RefreshCw, TriangleAlert } from '@lucide/vue'

// A status as an icon and its words. The icon never stands alone and the color is no carrier.
const props = defineProps<{
  kind: 'ok' | 'syncing' | 'needs_attention' | 'paused' | 'ending'
  label: string
}>()

const icons = {
  ok: CircleCheck,
  syncing: RefreshCw,
  needs_attention: TriangleAlert,
  paused: CirclePause,
  ending: Hourglass,
}
const icon = computed(() => icons[props.kind])
</script>

<template>
  <span
    class="inline-flex items-center gap-1 text-xs font-medium"
    :class="kind === 'needs_attention' ? 'text-destructive' : 'text-muted-foreground'"
    :data-health="kind"
  >
    <component :is="icon" class="size-3.5 shrink-0" aria-hidden="true" />
    <span>{{ label }}</span>
  </span>
</template>

<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleCheck, Clock, Hourglass, Pause, RefreshCw } from '@lucide/vue'

// A state as an icon and its words, so the color is never the only sign.
export type StateKind = 'good' | 'fault' | 'waiting' | 'paused' | 'syncing' | 'ending'
defineProps<{ kind: StateKind; label: string }>()

const looks = {
  good: { icon: CircleCheck, color: 'text-primary' },
  fault: { icon: Clock, color: 'text-destructive' },
  waiting: { icon: Clock, color: 'text-mark-amber-soft-foreground' },
  paused: { icon: Pause, color: 'text-mark-amber-soft-foreground' },
  syncing: { icon: RefreshCw, color: 'text-muted-foreground' },
  ending: { icon: Hourglass, color: 'text-muted-foreground' },
}
</script>

<template>
  <span
    class="inline-flex min-w-0 items-center gap-1.5 text-sm"
    :class="looks[kind].color"
    :data-state-kind="kind"
  >
    <component :is="looks[kind].icon" class="size-4 shrink-0" aria-hidden="true" />
    <span class="min-w-0">{{ label }}</span>
  </span>
</template>

<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ChevronRight } from '@lucide/vue'

// The tile of an account, a connection or a person: a head, the content and a footer with the state.
// The caller puts the attributes of `open` on one button in the head. That button covers the whole
// tile, so an action in the footer is a control of its own above it. Without an action the footer
// ends with a chevron. A tile without `label` opens nothing.
const props = defineProps<{ label?: string }>()
const emit = defineEmits<{ open: [] }>()

const open = computed(() => ({
  type: 'button' as const,
  'aria-label': props.label,
  'data-tile-open': '',
  class:
    'text-left outline-none after:absolute after:inset-0 after:rounded-xl focus-visible:after:ring-3 focus-visible:after:ring-ring',
  onClick: () => emit('open'),
}))
</script>

<template>
  <div
    class="relative flex h-full min-w-0 flex-col gap-3.5 rounded-xl border bg-card p-4.5 text-sm text-card-foreground"
    :class="label ? 'hover:border-primary' : undefined"
  >
    <slot name="head" :open="open" />
    <slot />
    <div
      v-if="$slots.state"
      class="mt-auto flex min-h-12.25 flex-wrap items-center gap-x-2.5 gap-y-2 border-t pt-3"
    >
      <slot name="state" />
      <div v-if="$slots.action" class="relative ml-auto"><slot name="action" /></div>
      <div v-else-if="label" class="ml-auto flex items-center gap-2.5">
        <slot name="note" />
        <ChevronRight class="size-4 shrink-0" aria-hidden="true" />
      </div>
    </div>
  </div>
</template>

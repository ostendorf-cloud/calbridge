<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowRight } from '@lucide/vue'

// The source and the target of a connection with an arrow between them, one below the other on a
// phone. The slot is the name of the source, which a tile makes its button.
const props = defineProps<{ row: ConnectionRow; boxed?: boolean }>()
const { t } = useI18n()
const ends = computed(() => [
  {
    side: 'source',
    name: props.row.sourceName,
    account: props.row.shared ? t('shares.received') : props.row.sourceAccount,
    provider: props.row.sourceProvider,
    color: props.row.sourceColor,
  },
  {
    side: 'target',
    name: props.row.targetName,
    account: props.row.targetAccount,
    provider: props.row.targetProvider,
    color: props.row.targetColor,
  },
])
</script>

<template>
  <div
    class="grid grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)] items-center gap-3 max-sm:grid-cols-1"
    :class="boxed ? 'rounded-lg bg-secondary p-3.5 [&_[data-mark]]:bg-card' : undefined"
  >
    <template v-for="end in ends" :key="end.side">
      <div v-if="end.side === 'target'" class="max-sm:ml-2 max-sm:justify-self-start">
        <ArrowRight class="size-4 text-primary max-sm:rotate-90" aria-hidden="true" />
        <span class="sr-only">{{ t('connections.list.to') }}</span>
      </div>
      <div class="flex min-w-0 items-center gap-3">
        <PersonMark v-if="end.provider === null" :name="end.name" small />
        <ProviderMark v-else :provider="end.provider" small data-mark />
        <div class="min-w-0">
          <p class="flex items-center gap-1.5 text-base leading-snug font-semibold">
            <CalendarDot v-if="end.color !== null" :color="end.color" />
            <slot v-if="end.side === 'source'" name="source"
              ><span class="min-w-0">{{ end.name }}</span></slot
            >
            <span v-else class="min-w-0">{{ end.name }}</span>
          </p>
          <p class="text-muted-foreground">{{ end.account }}</p>
        </div>
      </div>
    </template>
  </div>
</template>

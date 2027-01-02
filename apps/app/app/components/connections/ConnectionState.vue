<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert, TriangleAlert } from '@lucide/vue'

// What a person has to know or do about a connection: why the last run failed, copies that wait and
// the end. It shows nothing for a connection that works.
const props = defineProps<{ connection: Connection; row: ConnectionRow }>()
const { t } = useI18n()
const localePath = useLocalePath()

const error = computed(() => {
  const { status, share_id } = props.connection
  if (!status.error) return null
  if (share_id && status.error.code === 'calendar_gone' && status.error.calendar === 'source')
    return { key: 'shares.goneConnected', params: {} }
  const row = props.row
  return errorText(
    status.error,
    { calendar: row.sourceName, account: row.sourceAccount },
    { calendar: row.targetName, account: row.targetAccount },
  )
})
const ending = computed(() => props.connection.state === 'ending')
const waiting = computed(() => props.connection.status.copies_needs_attention)
const trouble = computed(() => props.connection.trouble && !error.value)
// The state can come from a calendar or its account alone, which the calendars page explains.
const calendars = computed(
  () => props.row.health === 'needs_attention' && !error.value && !trouble.value && waiting.value === 0,
)
const shown = computed(
  () => ending.value || error.value !== null || trouble.value || waiting.value > 0 || calendars.value,
)
</script>

<template>
  <section
    v-if="shown"
    class="flex flex-col gap-2 rounded-lg border p-3.5"
    :aria-label="t('connections.state.title')"
  >
    <p v-if="ending" class="flex gap-2">
      <CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      <span class="min-w-0">{{ t('connections.panel.endingNote') }}</span>
    </p>
    <StateMark
      v-if="row.health === 'needs_attention'"
      kind="fault"
      :label="t('connections.health.needs_attention')"
    />
    <p v-if="error" class="flex gap-2" data-connection-error>
      <TriangleAlert class="mt-0.5 size-4 shrink-0 text-destructive" aria-hidden="true" />
      <span class="min-w-0">{{ t(error.key, error.params) }}</span>
    </p>
    <p v-if="trouble">{{ t('shares.trouble') }}</p>
    <dl v-if="waiting > 0" class="flex gap-3">
      <dt class="text-muted-foreground">{{ t('connections.state.attention') }}</dt>
      <dd>{{ waiting }}</dd>
    </dl>
    <p v-if="calendars">
      {{ t('connections.state.calendars') }}
      <NuxtLink :to="localePath('/calendars')" class="underline">{{ t('nav.calendars') }}</NuxtLink>
    </p>
  </section>
</template>

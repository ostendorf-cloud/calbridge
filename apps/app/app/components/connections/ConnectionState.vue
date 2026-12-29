<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { TriangleAlert } from '@lucide/vue'

// What a connection is doing: its status, the last and the next run, the number of copies and
// why the last run failed.
const props = defineProps<{ connection: Connection; row: ConnectionRow }>()
const { t } = useI18n()
const { formatDate } = useFormat()

const status = computed(() => props.connection.status)
const error = computed(() => {
  if (!status.value.error) return null
  if (
    props.connection.share_id &&
    status.value.error.code === 'calendar_gone' &&
    status.value.error.calendar === 'source'
  )
    return { key: 'shares.goneConnected', params: {} }
  const row = props.row
  return errorText(
    status.value.error,
    { calendar: row.sourceName, account: row.sourceAccount },
    { calendar: row.targetName, account: row.targetAccount },
  )
})
</script>

<template>
  <section class="flex flex-col gap-2 rounded-md border p-3" :aria-label="t('connections.state.title')">
    <ConnectionsHealthMark :kind="row.health" :label="t(`connections.health.${row.health}`)" />
    <p v-if="connection.trouble && !error" class="text-sm">{{ t('shares.trouble') }}</p>
    <dl class="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-sm">
      <dt class="text-muted-foreground">{{ t('connections.state.lastRun') }}</dt>
      <dd>
        {{ status.last_run_at ? formatDate(status.last_run_at) : t('connections.state.never') }}
      </dd>
      <template v-if="status.next_run_at">
        <dt class="text-muted-foreground">{{ t('connections.state.nextRun') }}</dt>
        <dd>{{ formatDate(status.next_run_at) }}</dd>
      </template>
      <dt class="text-muted-foreground">{{ t('connections.state.copies') }}</dt>
      <dd>{{ status.copies_synced }}</dd>
      <template v-if="status.copies_needs_attention > 0">
        <dt class="text-muted-foreground">{{ t('connections.state.attention') }}</dt>
        <dd>{{ status.copies_needs_attention }}</dd>
      </template>
    </dl>
    <p v-if="error" class="flex gap-2 text-sm" data-connection-error>
      <TriangleAlert class="mt-0.5 size-4 shrink-0 text-destructive" aria-hidden="true" />
      <span>{{ t(error.key, error.params) }}</span>
    </p>
  </section>
</template>

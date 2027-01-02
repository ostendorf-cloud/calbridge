<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// Every connection as a tile: the accessible alternative of the graph. A tile opens the panel. Only a
// paused connection and one that needs attention have a button of their own.
const props = defineProps<{ rows: ConnectionRow[]; now: number; busy?: boolean }>()
const emit = defineEmits<{ select: [connectionId: string]; resume: [connectionId: string] }>()
const { t } = useI18n()
const { formatAgo } = useFormat()

const stateKinds = {
  ok: 'good',
  syncing: 'syncing',
  ending: 'ending',
  paused: 'paused',
  needs_attention: 'fault',
} as const

const names = (row: ConnectionRow) => ({ source: row.sourceName, target: row.targetName })
function stateText(row: ConnectionRow): string {
  return row.health === 'needs_attention' && row.errorCode
    ? t(`connections.errorShort.${row.errorCode}`)
    : t(`connections.health.${row.health}`)
}
function actionOf(row: ConnectionRow): 'resume' | 'check' | null {
  if (row.health === 'needs_attention') return 'check'
  return row.health === 'paused' && !row.shared ? 'resume' : null
}
const tiles = computed(() => props.rows.map((row) => ({ row, action: actionOf(row) })))
</script>

<template>
  <ul
    class="grid grid-cols-[repeat(auto-fill,minmax(min(100%,430px),1fr))] gap-4"
    :aria-label="t('connections.list.label')"
  >
    <li
      v-for="{ row, action } in tiles"
      :key="row.id"
      :data-connection="row.id"
      :data-layout-rows="action ?? undefined"
    >
      <EntityTile :label="t('connections.list.editNamed', names(row))" @open="emit('select', row.id)">
        <template #head="{ open }">
          <ConnectionsConnectionEnds :row="row">
            <template #source
              ><button v-bind="open" class="min-w-0">{{ row.sourceName }}</button></template
            >
          </ConnectionsConnectionEnds>
        </template>

        <dl class="flex flex-wrap gap-x-8 gap-y-2">
          <div>
            <dt class="text-muted-foreground">{{ t('connections.list.copied') }}</dt>
            <dd class="font-semibold">{{ t(`share.level.${row.level}`) }}</dd>
          </div>
          <div>
            <dt class="text-muted-foreground">{{ t('connections.state.copies') }}</dt>
            <dd class="font-semibold">{{ row.copiesSynced }}</dd>
          </div>
        </dl>
        <p v-if="row.errorCode && row.health !== 'needs_attention'" class="text-muted-foreground">
          {{ t(`connections.errorShort.${row.errorCode}`) }}
        </p>

        <template #state>
          <StateMark :kind="stateKinds[row.health]" :label="stateText(row)" />
        </template>
        <template #note>
          <span v-if="row.health === 'ok' && row.lastSyncedAt" class="text-muted-foreground">
            <span class="sr-only">{{ t('connections.list.synced', { time: '' }) }}</span>{{
              formatAgo(row.lastSyncedAt, now)
            }}
          </span>
        </template>
        <template v-if="action === 'resume'" #action>
          <UiButton
            variant="outline"
            class="max-sm:min-h-11"
            :disabled="busy"
            :aria-label="t('connections.list.resumeNamed', names(row))"
            @click="emit('resume', row.id)"
            >{{ t('connections.panel.resume') }}</UiButton
          >
        </template>
        <template v-else-if="action === 'check'" #action>
          <UiButton
            class="max-sm:min-h-11"
            :aria-label="t('connections.list.checkNamed', names(row))"
            @click="emit('select', row.id)"
            >{{ t('connections.list.check') }}</UiButton
          >
        </template>
      </EntityTile>
    </li>
  </ul>
</template>

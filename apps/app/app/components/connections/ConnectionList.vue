<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowRight, Pencil, Trash2 } from '@lucide/vue'

// Every connection as a row: the accessible alternative of the graph. A table from the width of a
// tablet, cards below it, so nothing scrolls sideways on a phone.
defineProps<{ rows: ConnectionRow[] }>()
const emit = defineEmits<{ select: [connectionId: string]; remove: [id: string] }>()
const { t } = useI18n()
const { formatDate } = useFormat()

function editName(row: ConnectionRow): string {
  return t('connections.list.editNamed', { source: row.sourceName, target: row.targetName })
}
</script>

<template>
  <div>
    <UiTable class="hidden md:table">
      <UiTableCaption class="sr-only">{{ t('connections.list.label') }}</UiTableCaption>
      <UiTableHeader>
        <UiTableRow>
          <UiTableHead>{{ t('connections.list.source') }}</UiTableHead>
          <UiTableHead>{{ t('connections.list.target') }}</UiTableHead>
          <UiTableHead>{{ t('connections.list.level') }}</UiTableHead>
          <UiTableHead>{{ t('connections.list.status') }}</UiTableHead>
          <UiTableHead class="w-24"
            ><span class="sr-only">{{ t('connections.list.action') }}</span></UiTableHead
          >
        </UiTableRow>
      </UiTableHeader>
      <UiTableBody>
        <UiTableRow v-for="row in rows" :key="row.id" :data-connection="row.id">
          <UiTableCell class="wrap-anywhere whitespace-normal">
            <div class="font-medium">{{ row.sourceName }}</div>
            <div class="text-xs text-muted-foreground">{{ row.sourceAccount }}</div>
          </UiTableCell>
          <UiTableCell class="wrap-anywhere whitespace-normal">
            <div class="font-medium">{{ row.targetName }}</div>
            <div class="text-xs text-muted-foreground">{{ row.targetAccount }}</div>
          </UiTableCell>
          <UiTableCell>{{ t(`connections.level.${row.level}`) }}</UiTableCell>
          <UiTableCell>
            <ConnectionsHealthMark :kind="row.health" :label="t(`connections.health.${row.health}`)" />
            <div v-if="row.errorCode" class="text-xs">{{ t(`connections.errorShort.${row.errorCode}`) }}</div>
            <div class="text-xs text-muted-foreground">
              {{ t('connections.list.copies', { count: row.copiesSynced }, row.copiesSynced) }} ·
              {{
                row.lastSyncedAt
                  ? t('connections.list.synced', { time: formatDate(row.lastSyncedAt) })
                  : t('connections.list.neverSynced')
              }}
            </div>
          </UiTableCell>
          <UiTableCell>
            <div class="flex flex-wrap gap-2">
              <UiButton
                variant="outline"
                size="sm"
                class="max-sm:min-h-11"
                :aria-label="editName(row)"
                @click="emit('select', row.id)"
              >
                <Pencil />{{ t('connections.list.edit') }}
              </UiButton>
              <UiButton
                v-if="row.state !== 'ending'"
                variant="outline"
                size="sm"
                class="max-sm:min-h-11"
                :aria-label="
                  t('connections.list.deleteNamed', { source: row.sourceName, target: row.targetName })
                "
                @click="emit('remove', row.id)"
                ><Trash2 />{{ t('connections.panel.delete') }}</UiButton
              >
            </div>
          </UiTableCell>
        </UiTableRow>
      </UiTableBody>
    </UiTable>

    <ul class="flex flex-col gap-3 md:hidden" :aria-label="t('connections.list.label')">
      <li
        v-for="row in rows"
        :key="row.id"
        class="flex flex-col gap-3 rounded-md border p-3 wrap-anywhere"
        :data-connection="row.id"
        :data-layout-rows="row.state === 'ending' ? 'ending' : undefined"
      >
        <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
          <span class="font-medium">{{ row.sourceName }}</span>
          <ArrowRight class="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
          <span class="font-medium">{{ row.targetName }}</span>
        </div>
        <div class="text-xs text-muted-foreground">{{ row.sourceAccount }} → {{ row.targetAccount }}</div>
        <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
          <span>{{ t(`connections.level.${row.level}`) }}</span>
          <ConnectionsHealthMark :kind="row.health" :label="t(`connections.health.${row.health}`)" />
        </div>
        <div v-if="row.errorCode" class="text-xs">{{ t(`connections.errorShort.${row.errorCode}`) }}</div>
        <div class="text-xs text-muted-foreground">
          {{ t('connections.list.copies', { count: row.copiesSynced }, row.copiesSynced) }} ·
          {{
            row.lastSyncedAt
              ? t('connections.list.synced', { time: formatDate(row.lastSyncedAt) })
              : t('connections.list.neverSynced')
          }}
        </div>
        <div class="flex flex-wrap gap-2">
          <UiButton
            variant="outline"
            class="min-h-11"
            :aria-label="editName(row)"
            @click="emit('select', row.id)"
          >
            <Pencil />{{ t('connections.list.edit') }}
          </UiButton>
          <UiButton
            v-if="row.state !== 'ending'"
            variant="outline"
            size="sm"
            class="max-sm:min-h-11"
            :aria-label="
              t('connections.list.deleteNamed', { source: row.sourceName, target: row.targetName })
            "
            @click="emit('remove', row.id)"
            ><Trash2 />{{ t('connections.panel.delete') }}</UiButton
          >
        </div>
      </li>
    </ul>
  </div>
</template>

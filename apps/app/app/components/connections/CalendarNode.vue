<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Handle, Position, type Node, type NodeProps } from '@xyflow/vue'

// A calendar in the graph: its color, its name, what the account may do with it and its status.
// The four handles are the places an arrow starts and ends. They are not shown.
const props = defineProps<NodeProps<Node<GraphCalendar>>>()
const { t } = useI18n()
const calendar = computed(() => props.data)
</script>

<template>
  <div class="flex h-full flex-col justify-center gap-1 rounded-md border bg-card px-3 text-card-foreground">
    <div class="flex items-center gap-2">
      <span
        class="size-3 shrink-0 rounded-full border"
        :style="{ backgroundColor: calendar.color }"
        aria-hidden="true"
      />
      <span class="truncate text-sm font-medium" :title="calendar.name"
        ><span>{{ calendar.name }}</span></span
      >
    </div>
    <div class="flex items-center justify-between gap-2">
      <span class="truncate text-xs text-muted-foreground">{{
        calendar.gone
          ? t('connections.errorShort.calendar_gone')
          : t(`connections.role.${calendar.accessRole}`)
      }}</span>
      <ConnectionsHealthMark :kind="calendar.health" :label="t(`connections.health.${calendar.health}`)" />
    </div>
    <Handle
      id="source-left"
      type="source"
      :position="Position.Left"
      aria-hidden="true"
      class="!pointer-events-none !opacity-0"
    />
    <Handle
      id="source-right"
      type="source"
      :position="Position.Right"
      aria-hidden="true"
      class="!pointer-events-none !opacity-0"
    />
    <Handle
      id="target-left"
      type="target"
      :position="Position.Left"
      aria-hidden="true"
      class="!pointer-events-none !opacity-0"
    />
    <Handle
      id="target-right"
      type="target"
      :position="Position.Right"
      aria-hidden="true"
      class="!pointer-events-none !opacity-0"
    />
  </div>
</template>

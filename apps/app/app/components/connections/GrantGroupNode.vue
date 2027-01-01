<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Node, NodeProps } from '@xyflow/vue'

// The frame of one connected account around its calendars.
const props = defineProps<NodeProps<Node<GraphGroup>>>()
const { t } = useI18n()
const group = computed(() => props.data)
</script>

<template>
  <div class="h-full rounded-lg border bg-muted/40">
    <div class="flex flex-col gap-1 px-3 pt-3">
      <span class="text-xs font-semibold uppercase tracking-wide text-muted-foreground">
        {{ group.provider === 'shared' ? t('shares.heading') : t(`connections.provider.${group.provider}`) }}
      </span>
      <span class="truncate text-sm font-medium" :title="group.email"
        ><span>{{ group.email }}</span></span
      >
      <ConnectionsHealthMark
        v-if="group.provider !== 'shared'"
        :kind="group.status === 'ok' ? 'ok' : 'needs_attention'"
        :label="t(`connections.grantStatus.${group.status}`)"
      />
    </div>
  </div>
</template>

<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import {
  MarkerType,
  VueFlow,
  setupVueFlow,
  type Edge,
  type EdgeProps,
  type Node,
  type NodeProps,
} from '@xyflow/vue'
import { Maximize, ZoomIn, ZoomOut } from '@lucide/vue'
import '@xyflow/vue/dist/base.css'

// The calendars as boxes in groups of one account, in a column for each provider, and every
// connection as an arrow. The canvas only shows and selects: arrows are not drawn here and boxes
// do not move. The list shows the same connections for whoever cannot use a canvas.
const props = defineProps<{ graph: Graph }>()
const emit = defineEmits<{ select: [connectionId: string] }>()
const { t } = useI18n()

const { zoomIn, zoomOut, fitView } = setupVueFlow()

// The slots of the canvas pass the props of any node. Each type of node knows its own data.
const groupProps = (props: NodeProps) => props as unknown as NodeProps<Node<GraphGroup>>
const calendarProps = (props: NodeProps) => props as unknown as NodeProps<Node<GraphCalendar>>
const connectionProps = (props: EdgeProps) => props as unknown as EdgeProps<Edge<EdgeData>>

const calendarNames = computed(() => new Map(props.graph.calendars.map((c) => [c.id, c.name])))

// `measured` keeps the arrows and their labels in place on a refresh. Without it the canvas draws
// them again, and a label that has the focus loses it.
const nodes = computed<Node[]>(() => [
  ...props.graph.groups.map((group): Node => ({
    id: group.id,
    type: 'grant',
    position: { x: group.x, y: group.y },
    data: group,
    style: { width: `${group.width}px`, height: `${group.height}px` },
    measured: { width: group.width, height: group.height },
    draggable: false,
    selectable: false,
    focusable: false,
  })),
  ...props.graph.calendars.map((calendar): Node => ({
    id: calendar.id,
    type: 'calendar',
    parentId: calendar.groupId,
    extent: 'parent',
    position: { x: calendar.x, y: calendar.y },
    data: calendar,
    style: { width: `${calendar.width}px`, height: `${calendar.height}px` },
    measured: { width: calendar.width, height: calendar.height },
    draggable: false,
    selectable: false,
    focusable: false,
  })),
])

const edges = computed<Edge[]>(() =>
  props.graph.edges.map((edge): Edge => {
    const source = calendarNames.value.get(edge.source) ?? ''
    const target = calendarNames.value.get(edge.target) ?? ''
    const data: EdgeData = {
      connectionId: edge.connectionId,
      level: edge.level,
      health: edge.health,
      name: t('connections.graph.edge', {
        source,
        target,
        level: t(`connections.level.${edge.level}`),
        health: t(`connections.health.${edge.health}`),
      }),
      labelT: edge.labelT,
      select: (id) => emit('select', id),
    }
    return {
      id: edge.id,
      type: 'connection',
      source: edge.source,
      target: edge.target,
      sourceHandle: `source-${edge.sourceSide}`,
      targetHandle: `target-${edge.targetSide}`,
      data,
      animated: edge.health === 'syncing',
      selectable: false,
      focusable: false,
      markerEnd: { type: MarkerType.ArrowClosed, color: edgeColor(edge.health) },
    }
  }),
)
</script>

<template>
  <div
    class="relative h-[70vh] min-h-96 overflow-hidden rounded-md border bg-card"
    role="group"
    :aria-label="t('connections.graph.label')"
  >
    <VueFlow
      class="[&>div:first-child]:[contain:paint]"
      :nodes="nodes"
      :edges="edges"
      :nodes-draggable="false"
      :nodes-connectable="false"
      :nodes-focusable="false"
      :edges-focusable="false"
      :elements-selectable="false"
      :zoom-on-scroll="false"
      :zoom-on-double-click="false"
      :min-zoom="0.2"
      :max-zoom="1.5"
      fit-view-on-init
      :fit-view-options="{ padding: 0.1 }"
    >
      <template #node-grant="nodeProps"
        ><ConnectionsGrantGroupNode v-bind="groupProps(nodeProps)"
      /></template>
      <template #node-calendar="nodeProps"
        ><ConnectionsCalendarNode v-bind="calendarProps(nodeProps)"
      /></template>
      <template #edge-connection="edgeProps"
        ><ConnectionsConnectionEdge v-bind="connectionProps(edgeProps)"
      /></template>
    </VueFlow>
    <div
      class="absolute right-3 bottom-8 flex flex-col gap-2"
      role="group"
      :aria-label="t('connections.graph.controls')"
    >
      <UiButton variant="outline" size="icon" :aria-label="t('connections.graph.zoomIn')" @click="zoomIn()">
        <ZoomIn />
      </UiButton>
      <UiButton variant="outline" size="icon" :aria-label="t('connections.graph.zoomOut')" @click="zoomOut()">
        <ZoomOut />
      </UiButton>
      <UiButton
        variant="outline"
        size="icon"
        :aria-label="t('connections.graph.fit')"
        @click="fitView({ padding: 0.1 })"
      >
        <Maximize />
      </UiButton>
    </div>
  </div>
</template>

<style>
/* The attribution of the library stays. Its colors follow the tokens, so it reads in both themes. */
.vue-flow__attribution {
  background: var(--card);
}
.vue-flow__attribution a {
  color: var(--muted-foreground);
}
/* The library raises every edge of a node with a parent above the label layer. The labels stay on top, so no curve crosses their text. */
.vue-flow__edgelabel-renderer {
  z-index: 1000;
}
/* Moving arrows tell nothing a person cannot read, and some people cannot bear them. */
@media (prefers-reduced-motion: reduce) {
  .vue-flow__edge.animated path {
    animation: none !important;
  }
}
</style>

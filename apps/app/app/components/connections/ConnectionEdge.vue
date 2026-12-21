<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { BaseEdge, EdgeLabelRenderer, Position, type Edge, type EdgeProps } from '@xyflow/vue'

// An arrow from the source to the target calendar. Its label is a button that opens the
// connection, so the arrow can be reached with the keyboard and read by a screen reader.
const props = defineProps<EdgeProps<Edge<EdgeData>>>()
const { t } = useI18n()
const data = computed(() => props.data as EdgeData)

const curve = computed(() => {
  const { sourceX, sourceY, targetX, targetY, sourcePosition, targetPosition } = props
  const side = (position: Position): Side => (position === Position.Left ? 'left' : 'right')
  return edgeCurve(
    { x: sourceX, y: sourceY },
    { x: targetX, y: targetY },
    side(sourcePosition),
    side(targetPosition),
  )
})
const path = computed(() => curvePath(curve.value))
const label = computed(() => curvePoint(curve.value, data.value.labelT))

const color = computed(() => edgeColor(data.value.health))
const dashed = computed(() => data.value.health === 'paused' || data.value.health === 'ending')
const style = computed(() => ({
  stroke: color.value,
  strokeWidth: 2,
  ...(dashed.value ? { strokeDasharray: '6 4' } : {}),
}))
</script>

<template>
  <BaseEdge :id="id" :path="path" :marker-end="markerEnd" :style="style" />
  <EdgeLabelRenderer>
    <button
      type="button"
      class="nodrag nopan pointer-events-auto absolute flex items-center gap-1.5 rounded-md border bg-card px-2 py-1 text-xs font-medium text-card-foreground shadow-xs outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
      :style="{
        transform: `translate(-50%, -50%) translate(${label.x}px, ${label.y}px)`,
        borderColor: color,
      }"
      :aria-label="data.name"
      :data-connection="data.connectionId"
      @click="data.select(data.connectionId)"
    >
      <!-- The trailing space keeps the words apart in the text of the button, which the check of the visible label against the name reads. -->
      <span>{{ `${t(`connections.level.${data.level}`)} ` }}</span>
      <ConnectionsHealthMark :kind="data.health" :label="t(`connections.health.${data.health}`)" />
    </button>
  </EdgeLabelRenderer>
</template>

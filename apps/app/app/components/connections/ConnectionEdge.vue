<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { BaseEdge, EdgeLabelRenderer, getBezierPath, Position, type Edge, type EdgeProps } from '@xyflow/vue'

// An arrow from the source to the target calendar. Its label is a button that opens the
// connection, so the arrow can be reached with the keyboard and read by a screen reader.
const props = defineProps<EdgeProps<Edge<EdgeData>>>()
const { t } = useI18n()
const data = computed(() => props.data as EdgeData)

// [path, label x, label y]
const path = computed<[string, number, number]>(() => {
  const { sourceX, sourceY, targetX, targetY, sourcePosition, targetPosition } = props
  if (sourcePosition === Position.Right && targetPosition === Position.Right) {
    // Both ends are on the right side of one column. The arrow bends out of the column, and the
    // way up bends further out than the way down, so two opposite connections do not overlap.
    const reach = 56 + Math.min(Math.abs(targetY - sourceY) * 0.15, 72) + (targetY < sourceY ? 28 : 0)
    const path = `M ${sourceX},${sourceY} C ${sourceX + reach},${sourceY} ${targetX + reach},${targetY} ${targetX},${targetY}`
    const x = (sourceX + 3 * (sourceX + reach) + 3 * (targetX + reach) + targetX) / 8
    return [path, x, (sourceY + targetY) / 2]
  }
  const [bezier, x, y] = getBezierPath({ sourceX, sourceY, targetX, targetY, sourcePosition, targetPosition })
  return [bezier, x, y]
})

const color = computed(() => edgeColor(data.value.health))
const dashed = computed(() => data.value.health === 'paused' || data.value.health === 'ending')
const style = computed(() => ({
  stroke: color.value,
  strokeWidth: 2,
  ...(dashed.value ? { strokeDasharray: '6 4' } : {}),
}))
</script>

<template>
  <BaseEdge :id="id" :path="path[0]" :marker-end="markerEnd" :style="style" />
  <EdgeLabelRenderer>
    <button
      type="button"
      class="nodrag nopan pointer-events-auto absolute flex items-center gap-1.5 rounded-md border bg-card px-2 py-1 text-xs font-medium text-card-foreground shadow-xs outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
      :style="{
        transform: `translate(-50%, -50%) translate(${path[1]}px, ${path[2]}px)`,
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

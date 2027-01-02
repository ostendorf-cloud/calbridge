// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@calbridge/api-client'

// The pure part of the connections view: where every box stands, and what a connection is
// doing. No component and no request in here, so tests run it with plain data.

export type Grant = Schemas['Grant']
export type Connection = Schemas['Connection']

/** What a person reads off a connection. Listed from the most to the least urgent. */
export type ConnectionHealth = 'ending' | 'paused' | 'needs_attention' | 'syncing' | 'ok'
export type CalendarHealth = 'ok' | 'needs_attention'

export type Side = 'left' | 'right'

export const layout = {
  columnWidth: 300,
  columnGap: 310,
  groupPadding: 12,
  groupHeader: 92,
  nodeHeight: 64,
  nodeGap: 8,
  groupGap: 24,
  /** The width of a label that has no estimate of its own. The e2e test checks the real boxes. */
  labelWidth: 180,
  labelHeight: 28,
  labelMargin: 6,
} as const

/**
 * An estimate of the width of a label from its two words: padding, border, icon and gaps, and
 * about 6.4 px for each character. A little more than the real width, never less for the languages
 * of the app, so the label pass keeps labels apart without one width for all.
 */
export function labelWidthFor(level: string, health: string): number {
  return Math.ceil(46 + 6.4 * (level.length + health.length))
}

export type Point = { x: number; y: number }
/** The four points of a cubic bezier curve: start, two controls, end. */
export type Curve = readonly [Point, Point, Point, Point]

function controlOffset(distance: number): number {
  return distance >= 0 ? 0.5 * distance : 0.25 * 25 * Math.sqrt(-distance)
}

/**
 * The curve of an arrow. Between two right sides it bends out of the column, and the way up
 * bends further out than the way down, so two opposite connections do not overlap. Otherwise it
 * is the curve that @xyflow/vue draws between a left and a right handle (curvature 0.25).
 */
export function edgeCurve(source: Point, target: Point, sourceSide: Side, targetSide: Side): Curve {
  if (sourceSide === 'right' && targetSide === 'right') {
    const reach = 140 + Math.min(Math.abs(target.y - source.y) * 0.15, 72) + (target.y < source.y ? 28 : 0)
    return [source, { x: source.x + reach, y: source.y }, { x: target.x + reach, y: target.y }, target]
  }
  const sourceControl =
    sourceSide === 'right'
      ? source.x + controlOffset(target.x - source.x)
      : source.x - controlOffset(source.x - target.x)
  const targetControl =
    targetSide === 'right'
      ? target.x + controlOffset(source.x - target.x)
      : target.x - controlOffset(target.x - source.x)
  return [source, { x: sourceControl, y: source.y }, { x: targetControl, y: target.y }, target]
}

/** The point of a curve at the parameter t, from 0 at the source to 1 at the target. */
export function curvePoint(curve: Curve, t: number): Point {
  const [a, b, c, d] = curve
  const u = 1 - t
  const w = [u * u * u, 3 * u * u * t, 3 * u * t * t, t * t * t] as const
  return {
    x: w[0] * a.x + w[1] * b.x + w[2] * c.x + w[3] * d.x,
    y: w[0] * a.y + w[1] * b.y + w[2] * c.y + w[3] * d.y,
  }
}

/** The `d` attribute of an SVG path for the curve. */
export function curvePath(curve: Curve): string {
  const [a, b, c, d] = curve
  return `M ${a.x},${a.y} C ${b.x},${b.y} ${c.x},${c.y} ${d.x},${d.y}`
}

export type GraphGroup = {
  id: string
  grantId: string
  provider: Grant['provider'] | 'shared'
  email: string
  status: Grant['status']
  statusReason: string | null
  column: number
  x: number
  y: number
  width: number
  height: number
}

export type GraphCalendar = {
  id: string
  groupId: string
  name: string
  color: string
  gone: boolean
  accessRole: Schemas['GrantCalendar']['access_role']
  health: CalendarHealth
  column: number
  /** The position inside the group. */
  x: number
  y: number
  width: number
  height: number
}

export interface GraphEdge {
  id: string
  connectionId: string
  source: string
  target: string
  level: Connection['level']
  health: ConnectionHealth
  /** The side of the box the arrow leaves and the side it arrives at. */
  sourceSide: Side
  targetSide: Side
  /** Where the label sits on the curve, from 0 at the source to 1 at the target. */
  labelT: number
}

export interface Graph {
  groups: GraphGroup[]
  calendars: GraphCalendar[]
  edges: GraphEdge[]
}

const providerOrder: readonly string[] = ['google', 'microsoft', 'icloud']

/** Known providers keep a fixed order, any other provider follows by name. */
function providerRank(provider: string): number {
  const index = providerOrder.indexOf(provider)
  return index === -1 ? providerOrder.length : index
}

function compareGrants(a: Grant, b: Grant): number {
  return (
    providerRank(a.provider) - providerRank(b.provider) ||
    a.provider.localeCompare(b.provider) ||
    a.email.localeCompare(b.email) ||
    a.id.localeCompare(b.id)
  )
}

function calendarHealth(grant: Grant, calendar: Grant['calendars'][number]): CalendarHealth {
  return calendar.gone || grant.status === 'needs_attention' || calendar.last_error_code !== null
    ? 'needs_attention'
    : 'ok'
}

type ErrorCode = Schemas['ConnectionErrorCode']

// The errors a person has to act on. The others pass by themselves and show only as text.
const needsAPerson: readonly ErrorCode[] = [
  'reauthorize',
  'write_not_granted',
  'target_not_owned',
  'forbidden',
  'not_found',
]

/** The health of a connection, from its state, its last run, its copies and its two accounts. */
export function connectionStatus(connection: Connection, grants: readonly Grant[]): ConnectionHealth {
  if (connection.state === 'ending') return 'ending'
  if (connection.status.error?.code === 'calendar_gone') return 'needs_attention'
  if (connection.state === 'paused') return 'paused'
  if (connection.trouble) return 'needs_attention'
  if (connection.status.copies_needs_attention > 0) return 'needs_attention'
  if (connection.status.error && needsAPerson.includes(connection.status.error.code)) return 'needs_attention'
  for (const grant of grants) {
    for (const calendar of grant.calendars) {
      const ends =
        calendar.id === connection.source_calendar_id || calendar.id === connection.target_calendar_id
      if (ends && calendarHealth(grant, calendar) === 'needs_attention') return 'needs_attention'
    }
  }
  return connection.status.last_synced_at === null ? 'syncing' : 'ok'
}

/**
 * One column for each provider, in it one group for each account, in it the calendars one below
 * the other. The positions only depend on the data, in a fixed order, so a refresh does not move
 * a box. A connection to a calendar that is not in the grants is left out.
 */
export function buildGraph(
  grants: readonly Grant[],
  connections: readonly Connection[],
  labelWidths: ReadonlyMap<string, number> = new Map(),
): Graph {
  const groups: GraphGroup[] = []
  const calendars: GraphCalendar[] = []
  const known = new Map<string, GraphCalendar>()

  const columns: Grant[][] = []
  let last = ''
  for (const grant of [...grants].sort(compareGrants)) {
    if (grant.provider !== last || columns.length === 0) {
      columns.push([])
      last = grant.provider
    }
    columns[columns.length - 1]?.push(grant)
  }

  const width = layout.columnWidth
  columns.forEach((column, columnIndex) => {
    let y = 0
    for (const grant of column) {
      const height =
        layout.groupHeader +
        grant.calendars.length * layout.nodeHeight +
        Math.max(grant.calendars.length - 1, 0) * layout.nodeGap +
        layout.groupPadding
      const groupId = `grant-${grant.id}`
      groups.push({
        id: groupId,
        grantId: grant.id,
        provider: grant.provider,
        email: grant.email,
        status: grant.status,
        statusReason: grant.status_reason,
        column: columnIndex,
        x: columnIndex * (width + layout.columnGap),
        y,
        width,
        height,
      })
      const ordered = [...grant.calendars].sort(
        (a, b) => a.name.localeCompare(b.name) || a.id.localeCompare(b.id),
      )
      ordered.forEach((calendar, index) => {
        const node: GraphCalendar = {
          id: calendar.id,
          groupId,
          name: calendar.name,
          color: calendar.color,
          gone: calendar.gone,
          accessRole: calendar.access_role,
          health: calendarHealth(grant, calendar),
          column: columnIndex,
          x: layout.groupPadding,
          y: layout.groupHeader + index * (layout.nodeHeight + layout.nodeGap),
          width: width - 2 * layout.groupPadding,
          height: layout.nodeHeight,
        }
        known.set(calendar.id, node)
        calendars.push(node)
      })
      y += height + layout.groupGap
    }
  })

  const shared = connections.filter((c) => c.share_id)
  if (shared.length) {
    const column = columns.length
    const groupId = 'shared-sources'
    groups.push({
      id: groupId,
      grantId: '',
      provider: 'shared',
      email: '',
      status: 'ok',
      statusReason: null,
      column,
      x: column * (width + layout.columnGap),
      y: 0,
      width,
      height: layout.groupHeader + shared.length * (layout.nodeHeight + layout.nodeGap) + layout.groupPadding,
    })
    shared.forEach((c, i) => {
      const node: GraphCalendar = {
        id: 'share-' + c.share_id,
        groupId,
        name: c.share_label ?? '',
        color: 'transparent',
        gone: c.status.error?.code === 'calendar_gone' && c.status.error.calendar === 'source',
        accessRole: 'reader',
        health: c.trouble ? 'needs_attention' : 'ok',
        column,
        x: layout.groupPadding,
        y: layout.groupHeader + i * (layout.nodeHeight + layout.nodeGap),
        width: width - 2 * layout.groupPadding,
        height: layout.nodeHeight,
      }
      known.set(node.id, node)
      calendars.push(node)
    })
  }
  const edges: GraphEdge[] = []
  for (const connection of connections) {
    const from = known.get(connection.source_calendar_id ?? 'share-' + connection.share_id)
    const to = known.get(connection.target_calendar_id)
    if (!from || !to) continue
    // Between columns the arrow runs from the facing sides. Inside a column it leaves and arrives on
    // the right, so it bends out of the column and does not cross the boxes in between.
    const sides: { sourceSide: Side; targetSide: Side } =
      from.column === to.column
        ? { sourceSide: 'right', targetSide: 'right' }
        : from.column < to.column
          ? { sourceSide: 'right', targetSide: 'left' }
          : { sourceSide: 'left', targetSide: 'right' }
    edges.push({
      ...sides,
      id: `connection-${connection.id}`,
      connectionId: connection.id,
      source: from.id,
      target: connection.target_calendar_id,
      level: connection.level,
      health: connectionStatus(connection, grants),
      labelT: 0.5,
    })
  }
  placeLabels(edges, calendars, groups, labelWidths)
  return { groups, calendars, edges }
}

const labelCandidates = [
  0.5, 0.45, 0.55, 0.4, 0.6, 0.35, 0.65, 0.3, 0.7, 0.25, 0.75, 0.2, 0.8, 0.15, 0.85, 0.1, 0.9,
] as const
const curveSamples = 24

type Box = { left: number; right: number; top: number; bottom: number }

function labelBox(center: Point, width: number): Box {
  const halfWidth = width / 2 + layout.labelMargin
  const halfHeight = layout.labelHeight / 2 + layout.labelMargin
  return {
    left: center.x - halfWidth,
    right: center.x + halfWidth,
    top: center.y - halfHeight,
    bottom: center.y + halfHeight,
  }
}

function boxesIntersect(a: Box, b: Box): boolean {
  return a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom
}

function inside(box: Box, point: Point): boolean {
  return point.x >= box.left && point.x <= box.right && point.y >= box.top && point.y <= box.bottom
}

/**
 * Sets labelT of every edge so that no label box lies on another and, where a place on its own
 * curve is free, no label lies on another curve. Edges are visited by connection id, so the result
 * does not depend on the order of the data. A lone edge keeps t = 0.5.
 */
function placeLabels(
  edges: GraphEdge[],
  calendars: readonly GraphCalendar[],
  groups: readonly GraphGroup[],
  labelWidths: ReadonlyMap<string, number>,
): void {
  const groupById = new Map(groups.map((g) => [g.id, g]))
  const nodeById = new Map(calendars.map((c) => [c.id, c]))
  const anchor = (id: string, side: Side): Point | null => {
    const node = nodeById.get(id)
    const group = node && groupById.get(node.groupId)
    if (!node || !group) return null
    const x = group.x + node.x
    return { x: side === 'right' ? x + node.width : x, y: group.y + node.y + node.height / 2 }
  }

  const items: { edge: GraphEdge; curve: Curve; samples: Point[] }[] = []
  for (const edge of [...edges].sort((a, b) => a.connectionId.localeCompare(b.connectionId))) {
    const from = anchor(edge.source, edge.sourceSide)
    const to = anchor(edge.target, edge.targetSide)
    if (!from || !to) continue
    const curve = edgeCurve(from, to, edge.sourceSide, edge.targetSide)
    const samples: Point[] = []
    for (let i = 0; i <= curveSamples; i++) samples.push(curvePoint(curve, i / curveSamples))
    items.push({ edge, curve, samples })
  }

  // Keep each label clear of calendar boxes and the account name above them.
  const nodeBoxes: Box[] = groups.map((group) => ({
    left: group.x,
    right: group.x + group.width,
    top: group.y,
    bottom: group.y + layout.groupHeader,
  }))
  for (const node of calendars) {
    const group = groupById.get(node.groupId)
    if (!group) continue
    const left = group.x + node.x
    const top = group.y + node.y
    nodeBoxes.push({ left, right: left + node.width, top, bottom: top + node.height })
  }

  // Every candidate of every label, best first: its own score is the cover of a calendar box,
  // the points of other curves in it, and the distance from the middle.
  type Option = { t: number; box: Box; score: number; onNode: boolean }
  const options = items.map((item): Option[] => {
    const width = labelWidths.get(item.edge.connectionId) ?? layout.labelWidth
    return labelCandidates
      .map((t) => {
        const box = labelBox(curvePoint(item.curve, t), width)
        const onNode = nodeBoxes.some((other) => boxesIntersect(box, other))
        let score = Math.abs(t - 0.5) + (onNode ? 1000 : 0)
        for (const other of items) {
          if (other !== item) for (const point of other.samples) if (inside(box, point)) score += 1
        }
        return { t, box, score, onNode }
      })
      .sort((a, b) => a.score - b.score)
  })

  // Search for labels that lie on no other label, first with none on a calendar box, then
  // without that demand. The first free choice wins, in the order of the edges. The search is
  // cut off after a number of steps, so a crowded graph cannot stall the view.
  const search = (allowOnNode: boolean): Option[] | null => {
    let steps = 0
    const chosen: Option[] = []
    const place = (index: number): boolean => {
      if (index === options.length) return true
      for (const option of options[index] ?? []) {
        if (steps++ > 20000) return false
        if (option.onNode && !allowOnNode) continue
        if (chosen.some((other) => boxesIntersect(option.box, other.box))) continue
        chosen.push(option)
        if (place(index + 1)) return true
        chosen.pop()
      }
      return false
    }
    return place(0) ? chosen : null
  }
  const found = search(false) ?? search(true)

  // Without a free choice every label takes its best place and the rest is left as it falls.
  items.forEach((item, index) => {
    item.edge.labelT = found?.[index]?.t ?? options[index]?.[0]?.t ?? 0.5
  })
}

export interface ConnectionRow {
  id: string
  /** The source belongs to another person, who shares it. Its name is the one of that person. */
  shared: boolean
  sourceName: string
  sourceAccount: string
  /** Null for a shared source: the API tells neither its provider nor its color. */
  sourceProvider: Grant['provider'] | null
  sourceColor: string | null
  targetName: string
  targetAccount: string
  targetProvider: Grant['provider']
  targetColor: string
  level: Connection['level']
  state: Connection['state']
  health: ConnectionHealth
  copiesSynced: number
  copiesNeedsAttention: number
  lastSyncedAt: string | null
  /** Why the last run failed, null when it worked. */
  errorCode: ErrorCode | null
}

/** The same connections as the graph shows, as rows for the tiles. A connection to an unknown calendar is left out. */
export function connectionRows(
  grants: readonly Grant[],
  connections: readonly Connection[],
): ConnectionRow[] {
  const calendars = new Map<
    string,
    { name: string; account: string; provider: Grant['provider']; color: string }
  >()
  for (const grant of grants) {
    for (const { id, name, color } of grant.calendars)
      calendars.set(id, { name, color, account: grant.email, provider: grant.provider })
  }
  const rows: ConnectionRow[] = []
  for (const connection of connections) {
    const source = connection.share_id
      ? { name: connection.share_label ?? '', account: '', provider: null, color: null }
      : calendars.get(connection.source_calendar_id ?? '')
    const target = calendars.get(connection.target_calendar_id)
    if (!source || !target) continue
    rows.push({
      id: connection.id,
      shared: !!connection.share_id,
      sourceName: source.name,
      sourceAccount: source.account,
      sourceProvider: source.provider,
      sourceColor: source.color,
      targetName: target.name,
      targetAccount: target.account,
      targetProvider: target.provider,
      targetColor: target.color,
      level: connection.level,
      state: connection.state,
      health: connectionStatus(connection, grants),
      copiesSynced: connection.status.copies_synced,
      copiesNeedsAttention: connection.status.copies_needs_attention,
      lastSyncedAt: connection.status.last_synced_at,
      errorCode: connection.status.error?.code ?? null,
    })
  }
  return rows
}

/** The color token of an arrow and its marker. Both themes define every token. */
export function edgeColor(health: ConnectionHealth): string {
  switch (health) {
    case 'needs_attention':
      return 'var(--destructive)'
    case 'paused':
    case 'ending':
      return 'var(--muted-foreground)'
    default:
      return 'var(--primary)'
  }
}

/** What the arrow component of the graph reads from its edge. */
export type EdgeData = {
  connectionId: string
  level: string
  health: ConnectionHealth
  /** The accessible name of the button: source, target, level and status. */
  name: string
  /** Where the label sits on the curve of the arrow. */
  labelT: number
  select: (connectionId: string) => void
}

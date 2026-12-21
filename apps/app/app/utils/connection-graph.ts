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
  columnGap: 260,
  groupPadding: 12,
  groupHeader: 92,
  nodeHeight: 64,
  nodeGap: 8,
  groupGap: 24,
} as const

export type GraphGroup = {
  id: string
  grantId: string
  provider: Grant['provider']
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
  return grant.status === 'needs_attention' || calendar.last_error_code !== null ? 'needs_attention' : 'ok'
}

/** The health of a connection, from its state, its copies and the two accounts it runs between. */
export function connectionStatus(connection: Connection, grants: readonly Grant[]): ConnectionHealth {
  if (connection.state === 'ending') return 'ending'
  if (connection.state === 'paused') return 'paused'
  if (connection.status.copies_needs_attention > 0) return 'needs_attention'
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
export function buildGraph(grants: readonly Grant[], connections: readonly Connection[]): Graph {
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

  const edges: GraphEdge[] = []
  for (const connection of connections) {
    const from = known.get(connection.source_calendar_id)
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
      source: connection.source_calendar_id,
      target: connection.target_calendar_id,
      level: connection.level,
      health: connectionStatus(connection, grants),
    })
  }
  return { groups, calendars, edges }
}

export interface ConnectionRow {
  id: string
  sourceName: string
  sourceAccount: string
  targetName: string
  targetAccount: string
  level: Connection['level']
  state: Connection['state']
  health: ConnectionHealth
  copiesSynced: number
  copiesNeedsAttention: number
  lastSyncedAt: string | null
}

/** The same connections as the graph shows, as rows for the list. A connection to an unknown calendar is left out. */
export function connectionRows(
  grants: readonly Grant[],
  connections: readonly Connection[],
): ConnectionRow[] {
  const calendars = new Map<string, { name: string; account: string }>()
  for (const grant of grants) {
    for (const calendar of grant.calendars)
      calendars.set(calendar.id, { name: calendar.name, account: grant.email })
  }
  const rows: ConnectionRow[] = []
  for (const connection of connections) {
    const source = calendars.get(connection.source_calendar_id)
    const target = calendars.get(connection.target_calendar_id)
    if (!source || !target) continue
    rows.push({
      id: connection.id,
      sourceName: source.name,
      sourceAccount: source.account,
      targetName: target.name,
      targetAccount: target.account,
      level: connection.level,
      state: connection.state,
      health: connectionStatus(connection, grants),
      copiesSynced: connection.status.copies_synced,
      copiesNeedsAttention: connection.status.copies_needs_attention,
      lastSyncedAt: connection.status.last_synced_at,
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
  select: (connectionId: string) => void
}

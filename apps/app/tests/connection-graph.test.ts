// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { makeConnections, makeGrants } from '../mock-api/fixtures'
import {
  buildGraph,
  connectionRows,
  connectionStatus,
  layout,
  type Connection,
  type Grant,
} from '../app/utils/connection-graph'

const grants = makeGrants()
const connections = makeConnections()

function grantsWith(change: (grants: Grant[]) => void): Grant[] {
  const copy = makeGrants()
  change(copy)
  return copy
}

function connectionWith(change: (connection: Connection) => void, index = 0): Connection {
  const copy = makeConnections()[index]
  if (!copy) throw new Error('no such connection')
  change(copy)
  return copy
}

describe('buildGraph', () => {
  const graph = buildGraph(grants, connections)

  it('makes one group for each account and one box for each calendar', () => {
    expect(graph.groups.map((g) => [g.provider, g.email])).toEqual([
      ['google', 'anna@example.org'],
      ['google', 'anna@work.example'],
      ['microsoft', 'anna@outlook.example'],
      ['icloud', 'anna@icloud.example'],
    ])
    expect(graph.calendars).toHaveLength(9)
    for (const calendar of graph.calendars) {
      expect(graph.groups.some((g) => g.id === calendar.groupId)).toBe(true)
    }
  })

  it('puts one column for each provider and stacks the accounts of a provider', () => {
    const [first, second, third] = graph.groups
    expect(first?.column).toBe(0)
    expect(second?.column).toBe(0)
    expect(third?.column).toBe(1)
    expect(first?.x).toBe(second?.x)
    expect(third?.x).toBe(layout.columnWidth + layout.columnGap)
    expect(first?.y).toBe(0)
    expect(second?.y).toBe((first?.height ?? 0) + layout.groupGap)
    expect(third?.y).toBe(0)
  })

  it('stacks the calendars of an account by name inside its group', () => {
    const names = graph.calendars.filter((c) => c.groupId === graph.groups[0]?.id)
    expect(names.map((c) => c.name)).toEqual(['Family', 'Holidays', 'Home'])
    expect(names.map((c) => c.y)).toEqual(
      [0, 1, 2].map((i) => layout.groupHeader + i * (layout.nodeHeight + layout.nodeGap)),
    )
    const group = graph.groups[0]
    const last = names[names.length - 1]
    expect((last?.y ?? 0) + (last?.height ?? 0) + layout.groupPadding).toBe(group?.height)
  })

  it('does not depend on the order of the data', () => {
    const shuffled = buildGraph(
      [...grants].reverse().map((g) => ({ ...g, calendars: [...g.calendars].reverse() })),
      [...connections].reverse(),
    )
    expect(shuffled.groups).toEqual(graph.groups)
    expect(shuffled.calendars).toEqual(graph.calendars)
  })

  it('keeps a known provider order and puts an unknown provider last', () => {
    const other = grantsWith((g) => {
      const first = g[0]
      if (first)
        g.push({
          ...first,
          id: 'x',
          provider: 'zimbra' as Grant['provider'],
          email: 'z@example.org',
          calendars: [],
        })
    })
    expect(buildGraph(other, []).groups.map((g) => g.provider)).toEqual([
      'google',
      'google',
      'microsoft',
      'icloud',
      'zimbra',
    ])
  })

  it('draws an arrow for every connection', () => {
    expect(graph.edges).toHaveLength(connections.length)
    const first = graph.edges[0]
    expect(first).toMatchObject({
      connectionId: connections[0]?.id,
      source: connections[0]?.source_calendar_id,
      target: connections[0]?.target_calendar_id,
      level: 'busy',
    })
  })

  it('leaves from the facing sides between columns and from the right inside one column', () => {
    const byId = new Map(graph.edges.map((e) => [e.connectionId, e]))
    const [homeToWork, workToOutlook, privateToHome] = connections
    expect(byId.get(homeToWork?.id ?? '')).toMatchObject({ sourceSide: 'right', targetSide: 'right' })
    expect(byId.get(workToOutlook?.id ?? '')).toMatchObject({ sourceSide: 'right', targetSide: 'left' })
    expect(byId.get(privateToHome?.id ?? '')).toMatchObject({ sourceSide: 'left', targetSide: 'right' })
  })

  it('leaves out a connection to a calendar that is unknown', () => {
    const broken = connectionWith((c) => {
      c.target_calendar_id = 'missing'
    })
    const result = buildGraph(grants, [broken, ...connections.slice(1)])
    expect(result.edges).toHaveLength(connections.length - 1)
    expect(result.edges.some((e) => e.connectionId === broken.id)).toBe(false)
  })

  it('has nothing for no data', () => {
    expect(buildGraph([], [])).toEqual({ groups: [], calendars: [], edges: [] })
  })

  it('marks a calendar of an account that needs attention, and a calendar with a failed read', () => {
    const health = new Map(graph.calendars.map((c) => [c.name, c.health]))
    expect(health.get('Outlook')).toBe('needs_attention')
    expect(health.get('Team')).toBe('needs_attention')
    expect(health.get('Home')).toBe('ok')
  })
})

describe('connectionStatus', () => {
  const cases: [string, Connection, Grant[], string][] = [
    ['an active connection that is synced', connectionWith(() => {}), grants, 'ok'],
    [
      'a connection that was never synced',
      connectionWith((c) => {
        c.status.last_synced_at = null
      }),
      grants,
      'syncing',
    ],
    [
      'a connection with copies that need attention',
      connectionWith((c) => {
        c.status.copies_needs_attention = 1
      }),
      grants,
      'needs_attention',
    ],
    [
      'a connection to an account that needs attention',
      connectionWith(() => {}, 1),
      grants,
      'needs_attention',
    ],
    [
      'a connection from an account that needs attention',
      connectionWith((c) => {
        c.source_calendar_id = '0197f2a0-0000-7000-8000-000000000121'
        c.target_calendar_id = '0197f2a0-0000-7000-8000-000000000101'
      }),
      grants,
      'needs_attention',
    ],
    [
      'a connection to a calendar whose read failed',
      connectionWith((c) => {
        c.target_calendar_id = '0197f2a0-0000-7000-8000-000000000112'
      }),
      grants,
      'needs_attention',
    ],
    [
      'a paused connection, even when an account needs attention',
      connectionWith((c) => {
        c.state = 'paused'
        c.status.copies_needs_attention = 4
      }),
      grants,
      'paused',
    ],
    [
      'an ending connection before everything else',
      connectionWith((c) => {
        c.state = 'ending'
        c.status.copies_needs_attention = 4
      }),
      grants,
      'ending',
    ],
  ]
  it.each(cases)('says what %s is', (_name, connection, accounts, want) => {
    expect(connectionStatus(connection, accounts)).toBe(want)
  })
})

describe('connectionRows', () => {
  it('lists the same connections as the graph, with the names of the calendars', () => {
    const rows = connectionRows(grants, connections)
    expect(rows.map((r) => r.id)).toEqual(buildGraph(grants, connections).edges.map((e) => e.connectionId))
    expect(rows[0]).toMatchObject({
      sourceName: 'Home',
      sourceAccount: 'anna@example.org',
      targetName: 'Work',
      targetAccount: 'anna@work.example',
      level: 'busy',
      health: 'ok',
      copiesSynced: 42,
    })
  })

  it('leaves out a connection to a calendar that is unknown', () => {
    const broken = connectionWith((c) => {
      c.source_calendar_id = 'missing'
    })
    expect(connectionRows(grants, [broken])).toEqual([])
  })
})

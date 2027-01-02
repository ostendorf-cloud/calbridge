// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import en from '../i18n/locales/en-US.json'
import de from '../i18n/locales/de-DE.json'
import { makeConnections, makeGrants } from '../mock-api/fixtures'
import {
  buildGraph,
  connectionRows,
  connectionStatus,
  curvePoint,
  labelWidthFor,
  edgeCurve,
  layout,
  type Graph,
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
  it('marks a gone calendar and a paused connection but preserves ending', () => {
    const data = grantsWith((g) => {
      const c = g[0]?.calendars[0]
      if (c) c.gone = true
    })
    const row = connectionWith((c) => {
      c.state = 'paused'
      c.status.error = { code: 'calendar_gone', calendar: 'source' }
    })
    expect(connectionStatus(row, data)).toBe('needs_attention')
    expect(buildGraph(data, [row]).calendars.find((cal) => cal.id === row.source_calendar_id)).toMatchObject({
      gone: true,
      health: 'needs_attention',
    })
    row.state = 'ending'
    expect(connectionStatus(row, data)).toBe('ending')
  })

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
    const byId = (edges: Graph['edges']) =>
      [...edges].sort((a, b) => a.connectionId.localeCompare(b.connectionId))
    expect(byId(shuffled.edges)).toEqual(byId(graph.edges))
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

  it('gives the provider and the color of both calendars', () => {
    const [home, work] = [grants[0]?.calendars[0], grants[1]?.calendars[0]]
    expect(connectionRows(grants, connections)[0]).toMatchObject({
      shared: false,
      sourceProvider: 'google',
      sourceColor: home?.color,
      targetProvider: 'google',
      targetColor: work?.color,
    })
    expect(connectionRows(grants, connections)[1]).toMatchObject({ targetProvider: 'microsoft' })
  })

  it('names the person of a shared source and neither a provider nor a color', () => {
    const shared = connectionWith((c) => {
      c.source_calendar_id = undefined
      c.share_id = 'share'
      c.share_label = 'Alex'
    })
    expect(connectionRows(grants, [shared])[0]).toMatchObject({
      shared: true,
      sourceName: 'Alex',
      sourceAccount: '',
      sourceProvider: null,
      sourceColor: null,
      targetName: 'Work',
    })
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

const words = {
  'en-US': en,
  'de-DE': de,
} as const

describe.each(['en-US', 'de-DE'] as const)('curves and labels in %s', (locale) => {
  const { level, health } = words[locale].connections
  const connections = makeConnections()
  const grants = makeGrants()
  const widths = new Map(
    connections.map((c) => [
      c.id,
      labelWidthFor(level[c.level as keyof typeof level], health[connectionStatus(c, grants)]),
    ]),
  )
  const graph = buildGraph(grants, connections, widths)
  const calendars = new Map(graph.calendars.map((c) => [c.id, c]))
  const groups = new Map(graph.groups.map((g) => [g.id, g]))
  const widthOf = (edge: Graph['edges'][number]) => widths.get(edge.connectionId) ?? layout.labelWidth

  function curveOf(edge: Graph['edges'][number]) {
    const anchor = (id: string, side: 'left' | 'right') => {
      const node = calendars.get(id)
      const group = node && groups.get(node.groupId)
      if (!node || !group) throw new Error('no such calendar')
      return {
        x: group.x + node.x + (side === 'right' ? node.width : 0),
        y: group.y + node.y + node.height / 2,
      }
    }
    return edgeCurve(
      anchor(edge.source, edge.sourceSide),
      anchor(edge.target, edge.targetSide),
      edge.sourceSide,
      edge.targetSide,
    )
  }
  const calendarId = (n: number) => `0197f2a0-0000-7000-8000-${String(n).padStart(12, '0')}`
  const edgeOf = (source: number, target: number) => {
    const edge = graph.edges.find((e) => e.source === calendarId(source) && e.target === calendarId(target))
    if (!edge) throw new Error(`no edge ${source} to ${target}`)
    return edge
  }
  const labelCenter = (edge: Graph['edges'][number]) => curvePoint(curveOf(edge), edge.labelT)

  it('starts at the source and ends at the target', () => {
    const curve = edgeCurve({ x: 10, y: 20 }, { x: 300, y: 90 }, 'right', 'left')
    expect(curvePoint(curve, 0)).toEqual({ x: 10, y: 20 })
    expect(curvePoint(curve, 1)).toEqual({ x: 300, y: 90 })
  })

  it('keeps the middle of a curve between two right sides', () => {
    const source = { x: 288, y: 100 }
    const target = { x: 288, y: 300 }
    const middle = curvePoint(edgeCurve(source, target, 'right', 'right'), 0.5)
    expect(middle.x - layout.labelWidth / 2).toBeGreaterThan(layout.columnWidth)
    expect(middle.y).toBeCloseTo(200)
  })

  it('keeps the middle of a curve between facing sides', () => {
    const middle = curvePoint(edgeCurve({ x: 0, y: 0 }, { x: 400, y: 100 }, 'right', 'left'), 0.5)
    expect(middle.x).toBeCloseTo(200)
    expect(middle.y).toBeCloseTo(50)
  })

  it('puts no two label boxes on each other', () => {
    for (const [i, a] of graph.edges.entries()) {
      for (const b of graph.edges.slice(i + 1)) {
        const ca = labelCenter(a)
        const cb = labelCenter(b)
        const apart =
          Math.abs(ca.x - cb.x) >= (widthOf(a) + widthOf(b)) / 2 ||
          Math.abs(ca.y - cb.y) >= layout.labelHeight
        expect(apart, `${a.connectionId} and ${b.connectionId}`).toBe(true)
      }
    }
  })

  it('keeps labels off account names', () => {
    for (const edge of graph.edges) {
      const c = labelCenter(edge)
      for (const group of graph.groups) {
        expect(
          c.x + widthOf(edge) / 2 <= group.x ||
            c.x - widthOf(edge) / 2 >= group.x + group.width ||
            c.y + layout.labelHeight / 2 <= group.y ||
            c.y - layout.labelHeight / 2 >= group.y + layout.groupHeader,
        ).toBe(true)
      }
    }
  })
  it('puts no label box on a calendar box', () => {
    for (const edge of graph.edges) {
      const c = labelCenter(edge)
      for (const node of graph.calendars) {
        const group = groups.get(node.groupId)
        if (!group) throw new Error('no group')
        const left = group.x + node.x
        const top = group.y + node.y
        const apart =
          c.x + widthOf(edge) / 2 <= left ||
          left + node.width <= c.x - widthOf(edge) / 2 ||
          c.y + layout.labelHeight / 2 <= top ||
          top + node.height <= c.y - layout.labelHeight / 2
        expect(apart, `${edge.connectionId} and ${node.name}`).toBe(true)
      }
    }
  })

  it('gives the two opposite connections of a pair different places', () => {
    const forward = labelCenter(edgeOf(102, 111))
    const back = labelCenter(edgeOf(111, 102))
    expect(Math.hypot(forward.x - back.x, forward.y - back.y)).toBeGreaterThan(layout.labelHeight)
  })

  it('does not put a label across another curve where its own curve has a free place', () => {
    const label = edgeOf(122, 101)
    const center = labelCenter(label)
    const other = curveOf(edgeOf(102, 111))
    for (let i = 0; i <= 24; i++) {
      const p = curvePoint(other, i / 24)
      const across =
        Math.abs(p.x - center.x) <= widthOf(label) / 2 && Math.abs(p.y - center.y) <= layout.labelHeight / 2
      expect(across).toBe(false)
    }
  })

  it('keeps the middle for a graph with one connection', () => {
    const [first] = connections
    if (!first) throw new Error('no connection')
    expect(buildGraph(grants, [first], widths).edges.map((e) => e.labelT)).toEqual([0.5])
  })
})

it('keeps a shared source reachable without a local calendar', () => {
  const c = connectionWith((c) => {
    delete c.source_calendar_id
    c.share_id = 'abc'
    c.share_label = 'Alex · abc'
    c.trouble = true
  })
  const graph = buildGraph(grants, [c])
  expect(graph.edges[0]?.source).toBe('share-abc')
  expect(connectionRows(grants, [c])[0]).toMatchObject({
    sourceName: 'Alex · abc',
    sourceAccount: '',
    health: 'needs_attention',
  })
})

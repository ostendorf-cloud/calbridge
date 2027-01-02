// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { makeConnections, makeOpenOffers } from '../mock-api/fixtures'
import { calendarUsage } from '../app/utils/calendar-usage'

const on = { id: 'a', tracked: true }
const off = { id: 'a', tracked: false }
const connection = (source: string, target: string) => ({
  ...makeConnections()[0]!,
  source_calendar_id: source,
  target_calendar_id: target,
})
const offer = (over: object) => ({ ...makeOpenOffers()[0]!, source_calendar_id: 'a', ...over })

describe('calendarUsage', () => {
  it('counts a source, the copies it takes and the offers that run', () => {
    expect(
      calendarUsage(
        on,
        [connection('a', 'b'), connection('c', 'a'), connection('b', 'c')],
        [
          offer({}),
          offer({ state: 'accepted' }),
          offer({ state: 'ended' }),
          offer({ state: 'expired' }),
          offer({ side: 'received' }),
          offer({ source_calendar_id: 'b' }),
        ],
      ),
    ).toEqual({ kind: 'used', connections: 2, shares: 2 })
  })

  it('counts a calendar that is only shared', () => {
    expect(calendarUsage(on, [], [offer({})])).toEqual({ kind: 'used', connections: 0, shares: 1 })
  })

  it('names a calendar that only takes copies, on or off', () => {
    const connections = [connection('b', 'a'), connection('c', 'a')]
    expect(calendarUsage(on, connections, [])).toEqual({ kind: 'target' })
    expect(calendarUsage(off, connections, [])).toEqual({ kind: 'target' })
  })

  it('tells an unused calendar from one that is off', () => {
    expect(calendarUsage(on, [connection('b', 'c')], [])).toEqual({ kind: 'unused' })
    expect(calendarUsage(off, [], [])).toEqual({ kind: 'off' })
  })
})

// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@calbridge/api-client'

/** What a calendar is used for. `target` only takes copies, `unused` is on and has no use yet. */
export type CalendarUsage =
  | { kind: 'used'; connections: number; shares: number }
  | { kind: 'target' }
  | { kind: 'unused' }
  | { kind: 'off' }

/** Counts the connections of a calendar, in both directions, and its open and accepted offers. */
export function calendarUsage(
  calendar: Pick<Schemas['GrantCalendar'], 'id' | 'tracked'>,
  connections: readonly Pick<Schemas['Connection'], 'source_calendar_id' | 'target_calendar_id'>[],
  shares: readonly Pick<Schemas['Share'], 'side' | 'state' | 'source_calendar_id'>[],
): CalendarUsage {
  const sources = connections.filter((c) => c.source_calendar_id === calendar.id).length
  const targets = connections.filter((c) => c.target_calendar_id === calendar.id).length
  const offers = shares.filter(
    (share) =>
      share.side === 'offered' &&
      (share.state === 'proposed' || share.state === 'accepted') &&
      share.source_calendar_id === calendar.id,
  ).length
  if (sources === 0 && offers === 0) {
    if (targets > 0) return { kind: 'target' }
    return { kind: calendar.tracked ? 'unused' : 'off' }
  }
  return { kind: 'used', connections: sources + targets, shares: offers }
}

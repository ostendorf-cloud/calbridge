// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@calbridge/api-client'

// The words for the error of a run: what happened and what to do about it. Pure functions, so the
// texts of every code and side are tested without a component.

/** The calendar a text names, by its name and the account it belongs to. */
export interface NamedCalendar {
  calendar: string
  account: string
}

export interface ErrorText {
  key: string
  params: Partial<NamedCalendar>
}

/** The codes whose text names one of the two calendars. */
const namesACalendar: readonly Schemas['ConnectionErrorCode'][] = [
  'reauthorize',
  'forbidden',
  'not_found',
  'calendar_gone',
  'write_not_granted',
  'target_not_owned',
]

export function errorText(
  error: NonNullable<Schemas['ConnectionError']>,
  source: NamedCalendar,
  target: NamedCalendar,
): ErrorText {
  const key = `connections.errorText.${error.code}`
  if (!namesACalendar.includes(error.code)) return { key, params: {} }
  // These two are only ever about the target.
  if (error.code === 'write_not_granted' || error.code === 'target_not_owned') return { key, params: target }
  if (error.code === 'calendar_gone' && error.calendar === null)
    return { key: 'connections.errorShort.calendar_gone', params: {} }
  if (error.calendar === null) return { key: `${key}_either`, params: {} }
  return { key, params: error.calendar === 'source' ? source : target }
}

// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@calbridge/api-client'

// The data of the mock API. Every value has the type of the generated contract, so a change of
// the contract fails the type check here.

const id = (n: number): string => `0197f2a0-0000-7000-8000-${String(n).padStart(12, '0')}`

export const me: Schemas['Me'] = {
  id: id(1),
  display_name: 'Anna Muster',
  locale: 'en',
  personal_organization_id: id(2),
}

const cal = (
  n: number,
  name: string,
  color: string,
  access_role: Schemas['GrantCalendar']['access_role'],
  last_error_code: string | null = null,
): Schemas['GrantCalendar'] => ({ id: id(n), name, color, access_role, tracked: true, last_error_code })

export function makeGrants(): Schemas['Grant'][] {
  return [
    {
      id: id(10),
      provider: 'google',
      email: 'anna@example.org',
      status: 'ok',
      status_reason: null,
      poll_interval_seconds: null,
      created_at: '2026-12-01T09:00:00Z',
      calendars: [
        cal(101, 'Home', '#1a73e8', 'owner'),
        cal(102, 'Family', '#188038', 'writer'),
        cal(103, 'Holidays', '#9334e6', 'reader'),
      ],
    },
    {
      id: id(11),
      provider: 'google',
      email: 'anna@work.example',
      status: 'ok',
      status_reason: null,
      poll_interval_seconds: 900,
      created_at: '2026-12-02T09:00:00Z',
      calendars: [cal(111, 'Work', '#d93025', 'owner'), cal(112, 'Team', '#e37400', 'writer', 'forbidden')],
    },
    {
      id: id(12),
      provider: 'microsoft',
      email: 'anna@outlook.example',
      status: 'needs_attention',
      status_reason: 'reauthorize',
      poll_interval_seconds: null,
      created_at: '2026-12-03T09:00:00Z',
      calendars: [
        cal(121, 'Outlook', '#0078d4', 'owner'),
        cal(122, 'Private', '#6b6b6b', 'owner'),
        cal(123, 'Birthdays', '#c239b3', 'reader'),
      ],
    },
    {
      id: id(13),
      provider: 'icloud',
      email: 'anna@icloud.example',
      status: 'needs_attention',
      status_reason: 'reauthorize',
      poll_interval_seconds: 900,
      created_at: '2026-12-04T09:00:00Z',
      calendars: [cal(131, 'Garden', '#34c759', 'owner')],
    },
  ]
}

export const connectionIds = {
  homeToWork: id(201),
  workToOutlook: id(202),
  privateToHome: id(203),
  homeToOutlook: id(204),
  familyToWork: id(205),
  workToFamily: id(206),
}

/** A save of this connection fails with 500, so the failed-save path can be tested. */
export const failingConnectionId = connectionIds.workToOutlook
/** This connection shows the change of its status at the second read of the list. */
export const changingConnectionId = connectionIds.workToFamily

const status = (
  copies_synced: number,
  copies_needs_attention: number,
  last_synced_at: string | null,
): Schemas['ConnectionStatus'] => ({ copies_synced, copies_needs_attention, last_synced_at })

const rule = (
  n: number,
  position: number,
  match: Schemas['ConnectionRuleMatch'],
  action: Schemas['ConnectionRuleAction'],
): Schemas['ConnectionRule'] => ({ id: id(300 + n), position, match, action })

export function makeConnections(): Schemas['ConnectionDetail'][] {
  const synced = '2026-12-21T08:30:00Z'
  const updated = '2026-12-20T12:00:00Z'
  return [
    {
      id: connectionIds.homeToWork,
      source_calendar_id: id(101),
      target_calendar_id: id(111),
      level: 'busy',
      max_level: 'title',
      state: 'active',
      status: status(42, 0, synced),
      updated_at: updated,
      rules: [rule(1, 0, { title_word: 'dentist' }, 'skip'), rule(2, 1, { title_word: 'lunch' }, 'title')],
    },
    {
      id: connectionIds.workToOutlook,
      source_calendar_id: id(111),
      target_calendar_id: id(121),
      level: 'title',
      max_level: 'title',
      state: 'active',
      status: status(17, 0, synced),
      updated_at: updated,
      rules: [rule(3, 0, { all_day: true }, 'busy')],
    },
    {
      id: connectionIds.privateToHome,
      source_calendar_id: id(122),
      target_calendar_id: id(101),
      level: 'busy',
      max_level: 'busy',
      state: 'paused',
      status: status(8, 0, synced),
      updated_at: updated,
      rules: [],
    },
    {
      id: connectionIds.homeToOutlook,
      source_calendar_id: id(101),
      target_calendar_id: id(123),
      level: 'details',
      max_level: 'details',
      state: 'active',
      status: status(30, 2, synced),
      updated_at: updated,
      rules: [],
    },
    {
      id: connectionIds.familyToWork,
      source_calendar_id: id(102),
      target_calendar_id: id(111),
      level: 'title',
      max_level: 'title',
      state: 'ending',
      status: status(5, 0, synced),
      updated_at: updated,
      rules: [],
    },
    {
      id: connectionIds.workToFamily,
      source_calendar_id: id(111),
      target_calendar_id: id(102),
      level: 'busy',
      max_level: 'busy',
      state: 'active',
      status: status(12, 0, synced),
      updated_at: updated,
      rules: [],
    },
  ]
}

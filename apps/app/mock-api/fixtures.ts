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

/** The sign-in methods of the account: a Google identity and one passkey. */
export const makeIdentities = () => [
  {
    id: id(1),
    provider: 'google',
    email: 'anna@example.org',
    created_at: '2026-01-02T10:00:00Z',
    last_used_at: '2026-12-20T09:00:00Z',
  },
  {
    id: id(3),
    provider: 'passkey',
    email: '',
    created_at: '2026-03-04T10:00:00Z',
    last_used_at: '2026-12-19T09:00:00Z',
  },
]

const cal = (
  n: number,
  name: string,
  color: string,
  access_role: Schemas['GrantCalendar']['access_role'],
  last_error_code: string | null = null,
  writable = access_role !== 'reader',
): Schemas['GrantCalendar'] => ({
  id: id(n),
  name,
  color,
  access_role,
  tracked: true,
  gone: false,
  writable,
  last_error_code,
})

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
        cal(102, 'Family', '#188038', 'writer', null, false),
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
      calendars: [
        cal(111, 'Work', '#d93025', 'owner'),
        cal(112, 'Team', '#e37400', 'writer', 'forbidden', false),
      ],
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
  error: Schemas['ConnectionError'] = null,
): Schemas['ConnectionStatus'] => ({
  copies_synced,
  copies_needs_attention,
  last_synced_at,
  last_run_at: last_synced_at,
  next_run_at: last_synced_at === null ? null : '2026-12-21T08:35:00Z',
  error,
})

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
      keep_copies: false,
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
      keep_copies: false,
      status: status(17, 0, synced, { code: 'unavailable', calendar: 'target' }),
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
      keep_copies: false,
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
      keep_copies: false,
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
      keep_copies: false,
      status: status(5, 0, synced, { code: 'reauthorize', calendar: 'target' }),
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
      keep_copies: false,
      status: status(12, 0, synced),
      updated_at: updated,
      rules: [],
    },
  ]
}

const entry = (
  n: number,
  action: string,
  minutesAgo: number,
  by_you: boolean,
  other_name: string,
  subject_type = 'share',
): Schemas['AuditEntry'] => ({
  id: id(500 + n),
  action,
  subject_type,
  subject_id: id(600 + n),
  at: new Date(Date.UTC(2026, 11, 20, 12, 0) - minutesAgo * 60_000).toISOString(),
  by_you,
  other_name,
})

/** One entry of each known action and one the app does not know, the newest first. 60 entries make a second page. */
export function makeAuditEntries(): Schemas['AuditEntry'][] {
  const first = [
    entry(1, 'share.ended', 1, false, 'Ben Beispiel'),
    entry(2, 'share.level_changed', 2, true, 'Ben Beispiel'),
    entry(3, 'share.accepted', 3, false, 'Ben Beispiel'),
    entry(4, 'share.offered', 4, true, ''),
    entry(5, 'share.expired', 5, true, 'Carl Dritter'),
    entry(6, 'identity.removed', 6, true, '', 'identity'),
    entry(7, 'identity.added', 7, true, '', 'identity'),
    entry(8, 'share.paused', 8, true, 'Ben Beispiel'),
  ]
  const rest = Array.from({ length: 52 }, (_, i) =>
    entry(9 + i, 'identity.added', 9 + i, true, '', 'identity'),
  )
  return [...first, ...rest]
}

/** An account without calendars, one with a single open offer, and one after a year of use. */
export const dataStates = ['empty', 'single', 'crowded'] as const
export type DataState = (typeof dataStates)[number]

const longWord = 'VeranstaltungskoordinationNordwest'

const offer = (n: number, to_email: string, over: Partial<Schemas['Share']> = {}): Schemas['Share'] => ({
  id: id(n),
  side: 'offered',
  state: 'proposed',
  other_name: '',
  to_email,
  level: 'busy',
  bound: false,
  source_gone: false,
  connected: false,
  ending: false,
  trouble: false,
  created_at: '2026-12-20T09:00:00Z',
  accepted_at: null,
  ended_at: null,
  expires_at: '2099-01-03T09:00:00Z',
  ...over,
})

export const longOfferAddress = 'community-calendar-administration-for-the-northern-district@example.org'

/** Offers that wait for an answer: one without a source, and one with a source and a long address. */
export const makeOpenOffers = (): Schemas['Share'][] => [
  offer(880, 'ben@example.org'),
  offer(881, longOfferAddress, { bound: true, source_calendar_id: id(101), level: 'details' }),
]

export function makeDataState(state: DataState) {
  if (state === 'empty') return { grants: [], connections: [], shares: [], auditEntries: [] }
  const [first] = makeGrants()
  if (!first) throw new Error('Missing grant fixture')
  if (state === 'single')
    return {
      grants: [{ ...first, calendars: first.calendars.slice(0, 1) }],
      connections: [],
      shares: [offer(880, 'ben@example.org')],
      auditEntries: [entry(1, 'share.offered', 1, true, '')],
    }
  const grants = Array.from({ length: 12 }, (_, g) => ({
    ...first,
    id: id(2000 + g),
    email: `team-${g + 1}-${longWord.toLowerCase()}@example.org`,
    calendars: Array.from({ length: 8 }, (_, c) =>
      cal(3000 + g * 10 + c, `${longWord} ${g + 1}.${c + 1}`, '#1a73e8', 'owner'),
    ),
  }))
  const [base] = makeConnections()
  if (!base) throw new Error('Missing connection fixture')
  const connections = Array.from({ length: 20 }, (_, n) => ({
    ...base,
    id: id(4000 + n),
    source_calendar_id: id(3000 + (n % 12) * 10),
    target_calendar_id: id(3001 + ((n + 1) % 12) * 10 + (n % 7)),
    status: status(12_840 + n, n % 5, '2026-12-21T08:30:00Z'),
    rules: [],
  }))
  const shares = Array.from({ length: 40 }, (_, n) => {
    const closed = n % 4 === 3
    return offer(5000 + n, `person-${n + 1}-${longWord.toLowerCase()}@example.org`, {
      bound: n % 2 === 1,
      source_calendar_id: n % 2 === 1 ? id(3000) : undefined,
      ...(closed ? { state: 'expired', expires_at: '2026-06-03T09:00:00Z' } : {}),
    })
  })
  const actions = ['share.offered', 'share.accepted', 'share.level_changed', 'share.ended', 'identity.added']
  const auditEntries = Array.from({ length: 365 }, (_, n) =>
    entry(1000 + n, actions[n % actions.length] ?? '', n * 24 * 60, n % 2 === 0, n % 3 ? 'Ben Beispiel' : ''),
  )
  return { grants, connections, shares, auditEntries }
}

// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { connectionErrorCodes } from '@calbridge/api-client'
import en from '../i18n/locales/en-US.json'
import de from '../i18n/locales/de-DE.json'
import { connectionStatus } from '../app/utils/connection-graph'
import { errorText } from '../app/utils/connection-error'
import { makeConnections } from '../mock-api/fixtures'

const source = { calendar: 'Home', account: 'anna@example.org' }
const target = { calendar: 'Work', account: 'anna@work.example' }

describe('the texts of an error', () => {
  it.each(connectionErrorCodes)('has a short and a full text in both languages for %s', (code) => {
    for (const calendar of ['source', 'target', null] as const) {
      const key = errorText({ code, calendar }, source, target).key.split('.').at(-1) as string
      for (const messages of [en, de]) {
        expect(messages.connections.errorText).toHaveProperty([key])
        expect(messages.connections.errorShort).toHaveProperty([code])
      }
    }
  })

  it('names the calendar of the side', () => {
    expect(errorText({ code: 'not_found', calendar: 'source' }, source, target).params).toEqual(source)
    expect(errorText({ code: 'calendar_gone', calendar: 'target' }, source, target).params).toEqual(target)
    expect(errorText({ code: 'not_found', calendar: 'target' }, source, target).params).toEqual(target)
    expect(errorText({ code: 'target_not_owned', calendar: null }, source, target).params).toEqual(target)
    expect(errorText({ code: 'unfinished', calendar: null }, source, target).params).toEqual({})
  })
})

describe('the health after a failed run', () => {
  const needsAPerson = [
    'reauthorize',
    'write_not_granted',
    'target_not_owned',
    'forbidden',
    'not_found',
    'calendar_gone',
  ]

  it.each(connectionErrorCodes)('follows the code %s', (code) => {
    const connection = makeConnections()[0]
    if (!connection) throw new Error('no connection')
    connection.status.error = { code, calendar: 'target' }
    expect(connectionStatus(connection, [])).toBe(needsAPerson.includes(code) ? 'needs_attention' : 'ok')
  })
})

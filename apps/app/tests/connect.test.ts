// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { connectFailures, grantStatusReasons } from '@calbridge/api-client'
import {
  calendarColor,
  canConnectAgain,
  canReplacePassword,
  connectErrorKey,
  connectResult,
  connectStartUrl,
  missingReadProvider,
  statusReasonKey,
} from '../app/utils/connect'

describe('the message of a failed connect', () => {
  it('has a key for every failure of the callback', () => {
    for (const code of connectFailures) expect(connectErrorKey(code)).toBe(`grants.connectError.${code}`)
  })

  it('has the generic key for an unknown or missing code', () => {
    expect(connectErrorKey('constructor')).toBe('grants.connectError.unknown')
    expect(connectErrorKey('')).toBe('grants.connectError.unknown')
    expect(connectErrorKey(null)).toBe('grants.connectError.unknown')
  })
})

describe('missingReadProvider', () => {
  it('names the provider of the two failures the person can fix there', () => {
    expect(missingReadProvider('google_calendar_read_required')).toBe('google')
    expect(missingReadProvider('microsoft_calendar_read_required')).toBe('microsoft')
  })

  it.each(['connect_failed', 'provider_unavailable', 'constructor', 'calendar_read_required', ''])(
    'has none for %j',
    (code) => {
      expect(missingReadProvider(code)).toBeNull()
    },
  )
})

describe('the message of the reason a grant needs attention', () => {
  it('has a key for every reason the app knows', () => {
    for (const reason of grantStatusReasons) expect(statusReasonKey(reason)).toBe(`grants.reason.${reason}`)
    expect(statusReasonKey('reauthorize')).toBe('grants.reason.reauthorize')
    expect(statusReasonKey('credential_unreadable')).toBe('grants.reason.credential_unreadable')
  })

  it('has the key of the provider where it has its own text', () => {
    expect(statusReasonKey('reauthorize', 'icloud')).toBe('grants.reason.icloud.reauthorize')
    expect(statusReasonKey('credential_unreadable', 'icloud')).toBe(
      'grants.reason.icloud.credential_unreadable',
    )
  })

  it('falls back to the generic key for a provider without its own text', () => {
    expect(statusReasonKey('reauthorize', 'microsoft')).toBe('grants.reason.reauthorize')
    expect(statusReasonKey('reauthorize', 'constructor')).toBe('grants.reason.reauthorize')
    expect(statusReasonKey('forbidden', 'icloud')).toBe('grants.reason.unknown')
    expect(statusReasonKey(null, 'icloud')).toBe('grants.reason.unknown')
  })

  it('has the generic key for another reason or none', () => {
    expect(statusReasonKey('forbidden')).toBe('grants.reason.unknown')
    expect(statusReasonKey('__proto__')).toBe('grants.reason.unknown')
    expect(statusReasonKey(null)).toBe('grants.reason.unknown')
    expect(statusReasonKey(undefined)).toBe('grants.reason.unknown')
  })
})

describe('connectResult', () => {
  it('reads the provider of a connect that worked', () => {
    expect(connectResult({ connected: 'microsoft' })).toEqual({ kind: 'connected', provider: 'microsoft' })
    expect(connectResult({ connected: ['google', 'microsoft'] })).toEqual({
      kind: 'connected',
      provider: 'google',
    })
  })

  it('reads the code of a connect that failed, and it wins over a success', () => {
    expect(connectResult({ connect_error: 'connect_failed' })).toEqual({
      kind: 'failed',
      code: 'connect_failed',
    })
    expect(connectResult({ connected: 'microsoft', connect_error: 'x' })).toEqual({
      kind: 'failed',
      code: 'x',
    })
  })

  it('has no result without a code or for a provider it does not know', () => {
    expect(connectResult({})).toBeNull()
    expect(connectResult({ connected: '', connect_error: '' })).toBeNull()
    expect(connectResult({ connected: 'icloud' })).toBeNull()
    expect(connectResult({ connected: 7, other: 'x' })).toBeNull()
  })
})

describe('connectStartUrl', () => {
  it('points at the start route of the provider at the API', () => {
    expect(connectStartUrl('https://api.example.com', 'microsoft')).toBe(
      'https://api.example.com/v1/connect/microsoft/start',
    )
    expect(connectStartUrl('https://api.example.com//', 'google')).toBe(
      'https://api.example.com/v1/connect/google/start',
    )
  })
})

describe('canConnectAgain', () => {
  const both = ['google', 'microsoft']

  it('is true for an account that needs attention at a provider the server has', () => {
    expect(canConnectAgain({ provider: 'microsoft', status: 'needs_attention' }, both)).toBe(true)
    expect(canConnectAgain({ provider: 'google', status: 'needs_attention' }, ['google'])).toBe(true)
  })

  it('is false for a provider the server does not have', () => {
    expect(canConnectAgain({ provider: 'google', status: 'needs_attention' }, ['microsoft'])).toBe(false)
    expect(canConnectAgain({ provider: 'microsoft', status: 'needs_attention' }, [])).toBe(false)
  })

  it('is false for a good account and for iCloud, which has no browser connect', () => {
    expect(canConnectAgain({ provider: 'microsoft', status: 'ok' }, both)).toBe(false)
    expect(canConnectAgain({ provider: 'icloud', status: 'needs_attention' }, [...both, 'icloud'])).toBe(
      false,
    )
  })
})

describe('canReplacePassword', () => {
  it.each([
    ['icloud', 'needs_attention', true],
    ['icloud', 'ok', false],
    ['google', 'needs_attention', false],
    ['microsoft', 'needs_attention', false],
    ['google', 'ok', false],
  ] as const)('%s with status %s is %s', (provider, status, expected) => {
    expect(canReplacePassword({ provider, status })).toBe(expected)
  })
})

describe('calendarColor', () => {
  it('keeps a hex color and drops everything else', () => {
    expect(calendarColor('#0078D4')).toBe('#0078D4')
    expect(calendarColor('red')).toBeNull()
    expect(calendarColor('#fff')).toBeNull()
    expect(calendarColor('#112233; background: url(x)')).toBeNull()
    expect(calendarColor('')).toBeNull()
  })
})

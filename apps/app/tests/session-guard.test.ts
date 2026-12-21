// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { guardSession, prefixedAddress, type Account } from '../app/utils/session-guard'

const account: Account = { id: '1', display_name: 'Anna', locale: 'en', personal_organization_id: '2' }
const deps = (user: Account | null) => ({ locale: 'en-US', loadSession: async () => user })

describe('guardSession', () => {
  it('sends a person without a session to the sign-in page', async () => {
    expect(await guardSession({ path: '/en-US/calendars' }, deps(null))).toEqual({
      redirect: '/en-US/sign-in',
    })
    expect(await guardSession({ path: '/en-US/settings' }, deps(null))).toEqual({
      redirect: '/en-US/sign-in',
    })
  })

  it('lets the public pages pass without a session', async () => {
    for (const path of ['/en-US/sign-in', '/en-US/invite', '/en-US/shares/accept', '/en-US/invite/']) {
      expect(await guardSession({ path }, deps(null))).toBeNull()
    }
  })

  it('lets a signed-in person pass and takes them off the sign-in page', async () => {
    expect(await guardSession({ path: '/en-US/calendars' }, deps(account))).toBeNull()
    expect(await guardSession({ path: '/en-US/sign-in' }, deps(account))).toEqual({
      redirect: '/en-US/calendars',
    })
  })

  it('reports an API that fails for another reason', async () => {
    const failing = {
      locale: 'en-US',
      loadSession: async () => {
        throw new Error('down')
      },
    }
    expect(await guardSession({ path: '/en-US/calendars' }, failing)).toEqual({ unavailable: true })
  })
})

describe('prefixedAddress', () => {
  it('puts the locale in front and keeps the fragment', () => {
    expect(prefixedAddress('/invite', '#tok', 'de-DE')).toBe('/de-DE/invite#tok')
    expect(prefixedAddress('/shares/accept', '#tok', 'en-US')).toBe('/en-US/shares/accept#tok')
    expect(prefixedAddress('/', '', 'en-US')).toBe('/en-US')
    expect(prefixedAddress('/settings/identities', '', 'de-DE', '?error=identity_in_use')).toBe(
      '/de-DE/settings?error=identity_in_use',
    )
    expect(prefixedAddress('/settings/identities', '', 'de-DE', '?linked=microsoft')).toBe(
      '/de-DE/settings?linked=microsoft',
    )
    expect(prefixedAddress('/calendars', '', 'de-DE', '?connected=microsoft')).toBe(
      '/de-DE/calendars?connected=microsoft',
    )
    expect(prefixedAddress('/sign-in', '', 'en-US', '?error=not_registered')).toBe(
      '/en-US/sign-in?error=not_registered',
    )
  })

  it('leaves every other path alone, old paths included', () => {
    expect(prefixedAddress('/invite/abc', '', 'en-US')).toBeNull()
    expect(prefixedAddress('/en-US/invite', '', 'en-US')).toBeNull()
    expect(prefixedAddress('/calendars/old', '', 'en-US')).toBeNull()
    expect(prefixedAddress('/settings', '', 'en-US')).toBeNull()
  })
})

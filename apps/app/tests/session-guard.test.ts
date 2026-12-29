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
  it('leaves the shared callback and mail fragments on their exact paths', () => {
    for (const route of ['/sign-in/return', '/account-mail', '/settings/identities', '//example.org'])
      expect(prefixedAddress(route, '#proof', 'de-DE')).toBeNull()
    expect(prefixedAddress('/invite', '#confirmation=test', 'de-DE')).toBe('/de-DE/invite#confirmation=test')
  })

  it('leaves every other path alone, old paths included', () => {
    expect(prefixedAddress('/invite/abc', '', 'en-US')).toBeNull()
    expect(prefixedAddress('/en-US/invite', '', 'en-US')).toBeNull()
    expect(prefixedAddress('/calendars/old', '', 'en-US')).toBeNull()
    expect(prefixedAddress('/settings', '', 'en-US')).toBeNull()
  })
})

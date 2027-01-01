// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { isAccountLanding } from '../app/utils/account-config'
import { guardSession, personalDestination, prefixedAddress, type Account } from '../app/utils/session-guard'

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
    for (const route of ['/sign-in/return', '/account-mail', '//example.org'])
      expect(prefixedAddress(route, '#proof', 'de-DE')).toBeNull()
    expect(prefixedAddress('/invite', '#confirmation=test', 'de-DE')).toBe('/de-DE/invite#confirmation=test')
  })

  it('leaves every other path alone, old paths included', () => {
    expect(prefixedAddress('/invite/abc', '', 'en-US')).toBeNull()
    expect(prefixedAddress('/en-US/invite', '', 'en-US')).toBeNull()
    expect(prefixedAddress('/calendars/old', '', 'en-US')).toBeNull()
    expect(prefixedAddress('/settings', '', 'en-US')).toBe('/en-US/settings')
  })
})

it('preserves the query and fragment of either form of a public link', async () => {
  for (const path of ['/invite', '/shares/accept']) {
    for (const suffix of ['', '/']) {
      expect(prefixedAddress(path + suffix, '#proof', 'de-DE', '?locale=en-US')).toBe(
        '/de-DE' + path + '?locale=en-US#proof',
      )
      expect(
        await guardSession({ path: '/de-DE' + path + suffix }, { ...deps(null), locale: 'de-DE' }),
      ).toBeNull()
    }
    expect(prefixedAddress(path + '//', '#proof', 'de-DE')).toBeNull()
  }
})

it('only exempts exact account landings with at most one final slash', async () => {
  for (const path of ['/account/return', '/sign-in/return', '/account-mail']) {
    for (const suffix of ['', '/']) {
      expect(isAccountLanding(path + suffix)).toBe(true)
      expect(prefixedAddress(path + suffix, '#proof', 'en-US', '?action=reset')).toBeNull()
    }
    for (const suffix of ['//', 's', '/other']) {
      expect(isAccountLanding(path + suffix)).toBe(false)
      expect(await guardSession({ path: path + suffix }, deps(null))).toEqual({ redirect: '/en-US/sign-in' })
    }
  }
})

it('keeps the deletion fragment and permits confirmation without a session', async () => {
  expect(prefixedAddress('/account-deletion', '#proof', 'de-DE')).toBe('/de-DE/account-deletion#proof')
  expect(
    await guardSession({ path: '/de-DE/account-deletion' }, { ...deps(null), locale: 'de-DE' }),
  ).toBeNull()
})

it('protects the account in both languages and keeps app settings separate', async () => {
  for (const locale of ['de-DE', 'en-US']) {
    expect(prefixedAddress('/account', '#a', locale, '?panel=profile')).toBe(
      '/' + locale + '/account?panel=profile#a',
    )
    expect(await guardSession({ path: '/' + locale + '/account' }, { ...deps(null), locale })).toEqual({
      redirect: '/' + locale + '/sign-in',
    })
  }
  expect(personalDestination({ tab: 'general' }, '#delete-account')).toBe('delete')
  expect(personalDestination({ linked: 'microsoft' }, '')).toBe('linked-sign-ins')
  expect(personalDestination({ tab: 'activity' }, '')).toBeUndefined()
  expect(personalDestination({}, '')).toBeUndefined()
})

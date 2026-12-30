// SPDX-License-Identifier: Elastic-2.0
import { matchesProviderReturnPath, type AccountConfig } from '#ui/accounts'

const returnPaths = ['/account/return', '/sign-in/return'] as const
export function providerLanding(path: string) {
  return returnPaths.find((candidate) => matchesProviderReturnPath(path, candidate))
}

export function isAccountLanding(path: string) {
  return !!providerLanding(path) || path === '/account-mail' || path === '/account-mail/'
}

export function accountConfig(): AccountConfig {
  return {
    mount: '/auth',
    csrfCookie: location.protocol === 'https:' ? '__Host-calbridge_csrf' : 'calbridge_csrf',
    providerReturnPath: returnPaths[0],
  }
}

export function mailLoginLocale(value: unknown) {
  return value === 'en-US' ? 'en-US' : 'de-DE'
}

// Read the invitation language at send time. The link can open in another browser.
export function mailLinkFetch(
  language: () => string,
  linkLocale: unknown,
): NonNullable<AccountConfig['fetch']> {
  return (request) => {
    const path = new URL(request.url).pathname
    if (path === '/auth/v1/email-sign-ins') request.headers.set('Accept-Language', language())
    if (path === '/auth/v1/email-sign-ins/confirm')
      request.headers.set('Accept-Language', mailLoginLocale(linkLocale))
    return fetch(request)
  }
}

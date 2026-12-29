// SPDX-License-Identifier: Elastic-2.0
import type { AccountConfig } from '#ui/accounts'

export function accountConfig(): AccountConfig {
  return {
    mount: '/auth',
    csrfCookie: location.protocol === 'https:' ? '__Host-calbridge_csrf' : 'calbridge_csrf',
    providerReturnPath: '/sign-in/return',
  }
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
      request.headers.set('Accept-Language', linkLocale === 'en-US' ? 'en-US' : 'de-DE')
    return fetch(request)
  }
}

// SPDX-License-Identifier: Elastic-2.0
import type { AccountConfig } from '#ui/accounts'

export function accountConfig(): AccountConfig {
  return {
    mount: '/auth',
    csrfCookie: location.protocol === 'https:' ? '__Host-calbridge_csrf' : 'calbridge_csrf',
    providerReturnPath: '/sign-in/return',
  }
}

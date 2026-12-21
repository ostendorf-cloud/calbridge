// SPDX-License-Identifier: Elastic-2.0

import { signInFailures } from '@calbridge/api-client'

const known: readonly string[] = signInFailures

/** The message key of the `error` the sign-in page got from the callback. An unknown one gets the generic text. */
export function signInErrorKey(code: string | null | undefined): string {
  return code && known.includes(code) ? `signInError.${code}` : 'signInError.unknown'
}

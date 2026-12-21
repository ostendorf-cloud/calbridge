// SPDX-License-Identifier: Elastic-2.0

import { linkFailures, signInFailures } from '@calbridge/api-client'

const known: readonly string[] = signInFailures
const knownLink: readonly string[] = linkFailures

/** The message key of the `error` the sign-in page got from the callback. An unknown one gets the generic text. */
export function signInErrorKey(code: string | null | undefined): string {
  return code && known.includes(code) ? `signInError.${code}` : 'signInError.unknown'
}

/** The message key of the `error` the settings page got when a link of an identity ended. */
export function linkErrorKey(code: string | null | undefined): string {
  return code && knownLink.includes(code) ? `settings.linkError.${code}` : 'settings.linkError.unknown'
}

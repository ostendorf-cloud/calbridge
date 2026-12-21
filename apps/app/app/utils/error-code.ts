// SPDX-License-Identifier: Elastic-2.0

import { errorCodes } from '@calbridge/api-client'

const known: readonly string[] = errorCodes

/** The message key of an API error code. An unknown code gets the generic message. */
export function errorMessageKey(code: string | null | undefined): string {
  return code && known.includes(code) ? `errors.code.${code}` : 'errors.code.unknown'
}

// SPDX-License-Identifier: Elastic-2.0

import { ApiError, fieldErrorCodes } from '@calbridge/api-client'
import { errorMessageKey } from './error-code'

const knownFieldCodes: readonly string[] = fieldErrorCodes

/** The message key of a field error code. An unknown code gets the generic message. */
export function fieldMessageKey(code: string): string {
  return knownFieldCodes.includes(code) ? `errors.field.${code}` : 'errors.field.unknown'
}

/** A first check of an address. The server has the last word. */
export function isEmailAddress(text: string): boolean {
  return text.length <= 254 && /^[^\s@]+@[^\s@]+$/.test(text)
}

/** The message key of an address the server refused. */
export function emailMessageKey(key: string | undefined): string | undefined {
  return key === 'errors.field.invalid_format' ? 'errors.email' : key
}

/** What a failed request tells the person: one message, and one message per field. */
export interface Failure {
  /** The error code of the API, `network` when the server did not answer. */
  code: string
  messageKey: string
  /** The message key per field path, for example `title`. */
  fields: Record<string, string>
}

export function describeFailure(error: unknown): Failure {
  if (error instanceof ApiError) {
    const fields: Record<string, string> = {}
    for (const item of error.problem?.errors ?? []) {
      fields[item.field] ??= fieldMessageKey(item.code)
    }
    return { code: error.code, messageKey: errorMessageKey(error.code), fields }
  }
  return { code: 'network', messageKey: 'errors.network', fields: {} }
}

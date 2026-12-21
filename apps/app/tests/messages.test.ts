// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { errorCodes, linkFailures, signInFailures } from '@calbridge/api-client'
import { errorMessageKey } from '../app/utils/error-code'
import { linkErrorKey, signInErrorKey } from '../app/utils/sign-in-error'

describe('the message of an error code', () => {
  it('has a key for every code of the contract', () => {
    for (const code of errorCodes) expect(errorMessageKey(code)).toBe(`errors.code.${code}`)
  })

  it('has the generic key for an unknown code', () => {
    expect(errorMessageKey('brand_new')).toBe('errors.code.unknown')
    expect(errorMessageKey(null)).toBe('errors.code.unknown')
  })
})

describe('the message of a sign-in error', () => {
  it('has a key for every failure of the callback', () => {
    for (const code of signInFailures) expect(signInErrorKey(code)).toBe(`signInError.${code}`)
  })

  it('has the generic key for an unknown or missing code', () => {
    expect(signInErrorKey('constructor')).toBe('signInError.unknown')
    expect(signInErrorKey('')).toBe('signInError.unknown')
    expect(signInErrorKey(undefined)).toBe('signInError.unknown')
  })
})

describe('the message of a failed link', () => {
  it('has a key for every failure of the link', () => {
    for (const code of linkFailures) expect(linkErrorKey(code)).toBe(`settings.linkError.${code}`)
  })

  it('has the generic key for an unknown or missing code', () => {
    expect(linkErrorKey('constructor')).toBe('settings.linkError.unknown')
    expect(linkErrorKey(null)).toBe('settings.linkError.unknown')
  })
})

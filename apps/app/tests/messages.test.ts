// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { errorCodes } from '@calbridge/api-client'
import { errorMessageKey } from '../app/utils/error-code'

describe('the message of an error code', () => {
  it('has a key for every code of the contract', () => {
    for (const code of errorCodes) expect(errorMessageKey(code)).toBe(`errors.code.${code}`)
  })

  it('has the generic key for an unknown code', () => {
    expect(errorMessageKey('brand_new')).toBe('errors.code.unknown')
    expect(errorMessageKey(null)).toBe('errors.code.unknown')
  })
})

// SPDX-License-Identifier: Elastic-2.0

import { expect, it } from 'vitest'
import { mailLoginLocale } from '../app/utils/account-config'

it.each([
  ['en-US', 'en-US'],
  ['de-DE', 'de-DE'],
  [undefined, 'de-DE'],
  ['en-GB', 'de-DE'],
  [['en-US'], 'de-DE'],
])('selects the mail sign-in language for %j', (value, expected) => {
  expect(mailLoginLocale(value)).toBe(expected)
})

// SPDX-License-Identifier: Elastic-2.0

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { parseLegalLinks } from '../app/utils/legal-settings.ts'

test('parseLegalLinks reads both addresses', () => {
  assert.deepEqual(
    parseLegalLinks({ imprint: 'https://example.com/imprint', privacyPolicy: 'https://example.com/p?x=1' }),
    { imprint: 'https://example.com/imprint', privacyPolicy: 'https://example.com/p?x=1' },
  )
})

test('parseLegalLinks gives nothing without values', () => {
  assert.deepEqual(parseLegalLinks({}), {})
  assert.deepEqual(parseLegalLinks({ imprint: '' }), {})
  assert.deepEqual(parseLegalLinks(null), {})
  assert.deepEqual(parseLegalLinks('text'), {})
})

test('parseLegalLinks drops an address that is not http or https', () => {
  assert.deepEqual(parseLegalLinks({ imprint: 'javascript:alert(1)', privacyPolicy: 'not a url' }), {})
})

// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { readFragmentToken } from '../app/utils/fragment-token'

const token = 'k3Hq0vQ1xXn4Yt5Lw2m9Rz8uVb7Cd6Ef1Gh0Ij3Kl4M'

describe('readFragmentToken', () => {
  it('reads the token after the hash', () => {
    expect(readFragmentToken(`#${token}`)).toBe(token)
    expect(readFragmentToken(token)).toBe(token)
  })

  it.each(['', '#', '#a b', '#a/b', '#<script>', `#${'a'.repeat(129)}`, '#a=b'])('refuses %j', (hash) => {
    expect(readFragmentToken(hash)).toBeNull()
  })
})

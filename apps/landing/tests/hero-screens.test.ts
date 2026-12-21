// SPDX-License-Identifier: Elastic-2.0

import { existsSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import { heroModes, heroScreenName, heroScreenSize, heroWidths } from '../shared/hero-screens'
import { locales } from '../shared/settings'

const names = locales.flatMap((locale) =>
  heroModes.flatMap((mode) => heroWidths.map((width) => heroScreenName(locale, mode, width))),
)

describe('the screenshots of the hero', () => {
  it('has eight different names', () => {
    expect(names).toHaveLength(8)
    expect(new Set(names).size).toBe(8)
  })

  it('has a committed file for each name', () => {
    for (const name of names) {
      expect(existsSync(fileURLToPath(new URL(`../public/screens/${name}`, import.meta.url))), name).toBe(
        true,
      )
    }
  })

  it('has the pixel size of the viewport times the device scale', () => {
    expect(heroScreenSize(1440)).toEqual({ width: 1440, height: 900 })
    expect(heroScreenSize(360)).toEqual({ width: 720, height: 1440 })
  })
})

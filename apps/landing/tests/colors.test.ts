// SPDX-License-Identifier: Elastic-2.0

import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

// The web app, the landing page and the documentation use one color scheme. Each has its own
// stylesheet, so this test keeps the three equal.
const files = [
  '../app/assets/css/landing.css',
  '../../app/app/assets/css/app.css',
  '../../docs/app/assets/css/main.css',
]

/** The tokens of one block of a stylesheet, such as `:root`. */
function tokens(file: string, selector: ':root' | '.dark'): Record<string, string> {
  const css = readFileSync(new URL(file, import.meta.url), 'utf8')
  const start = css.indexOf(`\n${selector} {`)
  if (start < 0) throw new Error(`${file} has no ${selector} block`)
  const block = css.slice(start, css.indexOf('\n}', start))
  return Object.fromEntries(
    [...block.matchAll(/^\s*(--[\w-]+):\s*([^;]+);/gm)].map((match) => [match[1]!, match[2]!]),
  )
}

const surfaces = [
  'background',
  'card',
  'popover',
  'secondary',
  'muted',
  'accent',
  'sidebar',
  'sidebar-accent',
]

describe('the color scheme', () => {
  it.each([':root', '.dark'] as const)('has the same %s tokens in all three stylesheets', (selector) => {
    const first = tokens(files[0]!, selector)
    expect(Object.keys(first).length).toBeGreaterThan(20)
    for (const file of files.slice(1)) expect(tokens(file, selector), file).toEqual(first)
  })

  it('has no gray surface in light', () => {
    const light = tokens(files[0]!, ':root')
    for (const surface of surfaces) {
      const value = light[`--${surface}`]!
      const [lightness, chroma] = /^oklch\(([\d.]+) ([\d.]+)/.exec(value)!.slice(1).map(Number)
      const white = lightness === 1 && chroma === 0
      expect(white || chroma! >= 0.01, `--${surface}: ${value}`).toBe(true)
    }
  })
})

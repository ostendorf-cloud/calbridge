// SPDX-License-Identifier: Elastic-2.0

import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

const file = '../../../packages/theme/tokens.css'

/** The tokens of one block of a stylesheet, such as `:root`. */
function tokens(selector: ':root' | '.dark'): Record<string, string> {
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
  it.each(['app', 'docs', 'landing'])('loads the shared theme in %s', (app) => {
    const config = readFileSync(new URL(`../../${app}/nuxt.config.ts`, import.meta.url), 'utf8')
    expect(config).toMatch(/css:\s*\[[^\]]*['"]@calbridge\/theme\/tokens\.css['"]/)
  })

  it.each([':root', '.dark'] as const)('defines the required roles in %s', (selector) => {
    const roles = tokens(selector)
    for (const role of [
      ...surfaces,
      'foreground',
      'card-foreground',
      'popover-foreground',
      'primary',
      'primary-foreground',
      'secondary-foreground',
      'muted-foreground',
      'accent-foreground',
      'destructive',
      'border',
      'input',
      'ring',
      'sidebar-foreground',
      'sidebar-primary',
      'sidebar-primary-foreground',
      'sidebar-accent-foreground',
      'sidebar-border',
      'sidebar-ring',
    ]) {
      expect(roles[`--${role}`], role).toBeTruthy()
    }
  })

  it('has no gray surface in light', () => {
    const light = tokens(':root')
    for (const surface of surfaces) {
      const value = light[`--${surface}`]!
      const [lightness, chroma] = /^oklch\(([\d.]+) ([\d.]+)/.exec(value)!.slice(1).map(Number)
      const white = lightness === 1 && chroma === 0
      expect(white || chroma! >= 0.01, `--${surface}: ${value}`).toBe(true)
    }
  })
})

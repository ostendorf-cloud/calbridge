// SPDX-License-Identifier: Elastic-2.0

import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

import sharp from 'sharp'
import { artwork, hex, root, tokens } from '../scripts/artwork'
import { calendarPath } from '@calbridge/theme/mark'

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
    for (const role of ['ring', 'sidebar-primary', 'sidebar-ring']) {
      expect(roles['--' + role]).toBe(roles['--primary'])
    }
    expect(roles['--sidebar-accent']).toBe(roles['--accent'])
    expect(roles['--primary']).toMatch(/ 120\)$/)
    expect(roles['--primary']).not.toBe(roles['--destructive'])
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

describe('brand artwork', () => {
  it('matches every committed file to the shared drawing and palette', async () => {
    for (const [path, expected] of await artwork()) {
      const actual = readFileSync(new URL(path, root))
      expect(actual.equals(Buffer.from(expected)), `Regenerate ${path} with task landing:og-images`).toBe(
        true,
      )
      if (path.endsWith('.svg')) expect(actual.toString()).toContain(calendarPath)
      if (path.includes('/og/') || path.includes('apple-touch')) {
        const dimensions = path.includes('/og/') ? [1200, 630] : [180, 180]
        const { width, height } = await sharp(actual).metadata()
        expect([width, height], path).toEqual(dimensions)
      }
    }
  })

  it.each(['', '-dark'])('keeps the manifest%s artwork inside the maskable circle', async (suffix) => {
    const dir = new URL('apps/app/public/', root)
    const manifest = JSON.parse(readFileSync(new URL(`manifest${suffix}.json`, dir), 'utf8'))
    const roles = tokens(suffix ? '.dark' : ':root')
    const background = hex(roles['--background']!)
    expect(manifest).toMatchObject({
      start_url: './',
      scope: './',
      display: 'standalone',
      theme_color: hex(roles['--primary']!),
      background_color: background,
    })
    expect(manifest.icons).toHaveLength(2)
    for (const size of [192, 512]) {
      const src = `icons/icon-${size}${suffix}.png`
      expect(manifest.icons).toContainEqual({
        src,
        sizes: `${size}x${size}`,
        purpose: 'any maskable',
        type: 'image/png',
      })
      const { data, info } = await sharp(readFileSync(new URL(src, dir)))
        .ensureAlpha()
        .raw()
        .toBuffer({ resolveWithObject: true })
      expect([info.width, info.height]).toEqual([size, size])
      const paper = Buffer.from(background.slice(1) + 'ff', 'hex').readUInt32BE()
      let radius = 0
      for (let i = 0; i < size * size; i++) {
        if (data.readUInt32BE(i * 4) !== paper)
          radius = Math.max(
            radius,
            Math.hypot((i % size) + 0.5 - size / 2, Math.floor(i / size) + 0.5 - size / 2),
          )
      }
      expect(radius / size).toBeGreaterThan(0.3)
      expect(radius / size).toBeLessThan(0.4)
    }
  })
})
function rgb(token: string) {
  return hex(token)
    .slice(1)
    .match(/../g)!
    .map((channel) => parseInt(channel, 16) / 255)
}

function over(ink: number[], opacity: number, paper: number[]) {
  return ink.map((value, i) => value * opacity + paper[i]! * (1 - opacity))
}

function contrast(first: number[], second: number[]) {
  const luminance = (rgb: number[]) =>
    rgb.reduce(
      (sum, c, i) =>
        sum + [0.2126, 0.7152, 0.0722][i]! * (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4),
      0,
    )
  const ratio = (luminance(first) + 0.05) / (luminance(second) + 0.05)
  return Math.max(ratio, 1 / ratio)
}

it.each([':root', '.dark'] as const)('keeps composited contrast in %s', (selector) => {
  const roles = tokens(selector)
  const color = (role: string) => rgb(roles['--' + role]!)
  const primary = color('primary')
  const page = color('background')
  // Maximum glow and the intersection of two grid lines in the landing hero.
  const glow = over(primary, selector === ':root' ? 0.1 : 0.14, page)
  const grid = over(color('foreground'), 0.04, over(color('foreground'), 0.04, glow))
  const pairs = {
    link: contrast(primary, page),
    tint: contrast(primary, color('accent')),
    hero: contrast(primary, grid),
    button: contrast(color('primary-foreground'), primary),
    hover: contrast(color('primary-foreground'), over(primary, 0.9, page)),
    graph: contrast(color('card-foreground'), color('card')),
    control: contrast(color('input'), page),
    focus: contrast(color('ring'), page),
  }
  for (const [name, ratio] of Object.entries(pairs)) {
    expect(ratio, name).toBeGreaterThanOrEqual(['control', 'focus'].includes(name) ? 3 : 4.5)
  }
})

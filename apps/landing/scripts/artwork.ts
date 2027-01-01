// SPDX-License-Identifier: Elastic-2.0

import brand from '../shared/brand.json' with { type: 'json' }
import { readFileSync } from 'node:fs'
import sharp from 'sharp'
import { calendarPath, strokeWidth } from '@calbridge/theme/mark'
import { locales } from '../shared/settings.ts'
import { ogHeight, ogName, ogWidth } from '../shared/og.ts'

export const root = new URL('../../../', import.meta.url)

export function tokens(selector: ':root' | '.dark'): Record<string, string> {
  const css = readFileSync(new URL('packages/theme/tokens.css', root), 'utf8')
  const block = css.split(selector + ' {')[1]?.split('}')[0]
  if (!block) throw new Error(`Missing ${selector} in tokens.css`)
  const roles = Object.fromEntries(
    [...block.matchAll(/(--[\w-]+):\s*([^;]+);/g)].map(([, name, value]) => [name!, value!]),
  )
  const inherited = selector === '.dark' ? tokens(':root') : {}
  function resolve(name: string, path: string[]): string {
    const value = roles[name] ?? inherited[name]
    if (!value || path.includes(name)) throw new Error(`Invalid reference to ${name} in ${selector}`)
    return value.replace(/var\((--[\w-]+)\)/g, (_, ref: string) => resolve(ref, [...path, name]))
  }
  return Object.fromEntries(Object.keys(roles).map((name) => [name, resolve(name, [])]))
}

// OKLCH to linear sRGB via the inverse OKLab transform, then clip and encode each channel.
export function hex(value: string) {
  const match = /^oklch\(([\d.]+) ([\d.]+) ([\d.]+)\)$/.exec(value)
  if (!match) throw new Error(`Expected OKLCH, got ${value}`)
  const light = Number(match[1])
  const hue = (Number(match[3]) * Math.PI) / 180
  const a = Number(match[2]) * Math.cos(hue)
  const b = Number(match[2]) * Math.sin(hue)
  const l = (light + 0.3963377774 * a + 0.2158037573 * b) ** 3
  const m = (light - 0.1055613458 * a - 0.0638541728 * b) ** 3
  const s = (light - 0.0894841775 * a - 1.291485548 * b) ** 3
  return (
    '#' +
    [
      4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
      -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
      -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s,
    ]
      .map((channel) => {
        const v = Math.max(0, Math.min(1, channel))
        const encoded = v <= 0.0031308 ? 12.92 * v : 1.055 * v ** (1 / 2.4) - 0.055
        return Math.round(255 * encoded)
          .toString(16)
          .padStart(2, '0')
      })
      .join('')
  )
}

const mark = `<path d="${calendarPath}" fill="none" stroke-width="${strokeWidth}" stroke-linecap="round" stroke-linejoin="round"/>`
const svg = '<svg xmlns="http://www.w3.org/2000/svg"'
const json = (value: unknown) => JSON.stringify(value, null, 2) + '\n'

function picture(width: number, height: number, size: number, ink: string, paper: string, footer = false) {
  const source = `${svg} width="${width}" height="${height}">
  <rect width="100%" height="100%" fill="${paper}"/>
  ${footer ? `<rect y="${height - 16}" width="100%" height="16" fill="${ink}"/>` : ''}
  <g transform="translate(${(width - size) / 2} ${(height - size) / 2}) scale(${size / 24})" stroke="${ink}">${mark}</g>
</svg>`
  return sharp(Buffer.from(source)).png({ compressionLevel: 9 }).toBuffer()
}

export async function artwork() {
  const files = new Map<string, string | Buffer>()
  const light = tokens(':root')
  const dark = tokens('.dark')
  const colors = { light: hex(light['--primary']!), dark: hex(dark['--primary']!) }
  files.set('packages/theme/colors.json', json(colors))
  files.set('apps/app/public/mail-mark.png', await picture(102, 102, 102, '#ffffff', 'none'))
  const favicon = `${svg} viewBox="0 0 24 24">
  <style>path { stroke: ${colors.light} } @media (prefers-color-scheme: dark) { path { stroke: ${colors.dark} } }</style>
  ${mark}
</svg>\n`
  for (const mode of ['light', 'dark'] as const) {
    const roles = mode === 'light' ? light : dark
    const suffix = mode === 'light' ? '' : '-dark'
    const ink = colors[mode]
    const paper = hex(roles['--background']!)
    const touch = await picture(180, 180, 144, ink, paper)
    for (const app of ['app', 'landing', 'docs']) {
      files.set(`apps/${app}/public/favicon.svg`, favicon)
      files.set(`apps/${app}/public/apple-touch-icon${suffix}.png`, touch)
    }
    files.set(
      `apps/docs/public/wordmark${suffix}.svg`,
      `${svg} viewBox="0 0 132 24">
  <g stroke="${ink}">${mark}</g>
  <text x="32" y="17.5" font-family="system-ui, sans-serif" font-size="16" font-weight="600" fill="${hex(roles['--foreground']!)}">${brand.app.name}</text>
</svg>\n`,
    )
    const icons = []
    for (const size of [192, 512]) {
      const src = `icons/icon-${size}${suffix}.png`
      // The drawing fits inside a circle of radius 40% of the tile even at its outer corners.
      files.set('apps/app/public/' + src, await picture(size, size, size * 0.64, ink, paper))
      icons.push({ src, sizes: `${size}x${size}`, type: 'image/png', purpose: 'any maskable' })
    }
    files.set(
      `apps/app/public/manifest${suffix}.json`,
      json({
        name: brand.app.name,
        short_name: brand.app.name,
        start_url: './',
        scope: './',
        display: 'standalone',
        background_color: paper,
        theme_color: ink,
        icons,
      }),
    )
  }
  const preview = await picture(ogWidth, ogHeight, 432, colors.light, hex(light['--background']!), true)
  for (const locale of locales) files.set('apps/landing/public/og/' + ogName(locale), preview)
  return files
}

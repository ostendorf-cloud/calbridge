// SPDX-License-Identifier: Elastic-2.0

import colors from './colors.json' with { type: 'json' }

export function browserHead(base: string, mode?: string, install = false) {
  const suffix = mode === 'dark' ? '-dark' : ''
  const favicon = { key: 'favicon', rel: 'icon', type: 'image/svg+xml', href: base + 'favicon.svg' } as const
  const touch = {
    key: 'touch',
    rel: 'apple-touch-icon',
    href: base + 'apple-touch-icon' + suffix + '.png',
  } as const
  const manifest = { key: 'manifest', rel: 'manifest', href: base + 'manifest' + suffix + '.json' } as const
  const link = install ? [favicon, touch, manifest] : [favicon, touch]
  // Keep the two media queries stable across hydration. An explicit choice overrides both.
  const meta = Object.entries(colors).map(([scheme, fallback]) => ({
    name: 'theme-color',
    content: mode === 'dark' || mode === 'light' ? colors[mode] : fallback,
    media: `(prefers-color-scheme: ${scheme})`,
  }))
  return { link, meta }
}

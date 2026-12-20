// SPDX-License-Identifier: Elastic-2.0

// `task landing:og-images`: makes the picture for link previews, one file for each language.
//
// A link preview wants a picture of 1200 by 630 pixels from the own origin. The picture shows the
// mark on the background color of the light theme. It has no text, so it needs no font. It is
// drawn from an SVG and saved as PNG, so it needs no request to another origin. The files are
// committed. Run it again after the mark changed.
import { mkdir } from 'node:fs/promises'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import sharp from 'sharp'
import { locales } from '../shared/settings.ts'
import { ogHeight, ogName, ogWidth } from '../shared/og.ts'

const outDir = fileURLToPath(new URL('../public/og', import.meta.url))
const accent = '#00656e'

await mkdir(outDir, { recursive: true })
for (const locale of locales) {
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="${ogWidth}" height="${ogHeight}" viewBox="0 0 ${ogWidth} ${ogHeight}">
  <rect width="${ogWidth}" height="${ogHeight}" fill="#ffffff"/>
  <rect y="${ogHeight - 16}" width="${ogWidth}" height="16" fill="${accent}"/>
  <g transform="translate(${(ogWidth - 24 * 18) / 2} ${(ogHeight - 24 * 18) / 2}) scale(18)" fill="none" stroke="${accent}" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round">
    <rect x="1" y="5" width="7" height="14" rx="1.6"/><path d="M1 9h7"/>
    <rect x="16" y="5" width="7" height="14" rx="1.6"/><path d="M16 9h7"/>
    <path d="M9.5 14h4.5M12 12l2 2-2 2"/>
  </g>
</svg>`
  const target = join(outDir, ogName(locale))
  await sharp(Buffer.from(svg)).png({ compressionLevel: 9 }).toFile(target)
  console.log(`og-image: ${locale} -> ${target}`)
}

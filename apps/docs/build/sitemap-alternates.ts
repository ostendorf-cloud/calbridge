// SPDX-License-Identifier: Elastic-2.0

// Corrects the sitemaps that the sitemap module writes for the documentation. It runs once, after
// the prerender, on the files in the public folder:
//
// - The index lists only the languages of the site. The module lists a sitemap for every language
//   of the theme, and most of them have no address.
// - Every address lists the alternate links of all its languages. The module knows only the
//   languages that the content source pairs, so a page of the API reference has no link to its
//   German version, while the head of the page has one.
import { readdir, readFile, rm, writeFile } from 'node:fs/promises'
import { join } from 'node:path'

const urlBlock = /<url>[\s\S]*?<\/url>/g
const locOf = /<loc>\s*([^<\s]+)\s*<\/loc>/

/** The address without the placeholders of the base path, which a build writes once or twice. */
function plain(loc: string): string {
  return loc.replace(/(\/__ss_base__)+/g, '')
}

/** Splits an address into the page and its language. The default language has no prefix. */
export function pageOf(
  loc: string,
  locales: string[],
  defaultLocale: string,
): { key: string; locale: string } {
  const address = plain(loc)
  const match = /^(https?:\/\/[^/]+)(\/[^/]+)?(\/.*)?$/.exec(address)
  const first = match?.[2]?.slice(1)
  if (match && first && locales.includes(first) && first !== defaultLocale) {
    return { key: `${match[1]}${match[3] ?? ''}`, locale: first }
  }
  return { key: address, locale: defaultLocale }
}

/** Writes the alternate links of every address of the sitemaps of the languages. Returns the new files. */
export function withAlternates(
  files: Map<string, string>,
  locales: string[],
  defaultLocale: string,
): Map<string, string> {
  const groups = new Map<string, Map<string, string>>()
  for (const text of files.values()) {
    for (const block of text.match(urlBlock) ?? []) {
      const loc = locOf.exec(block)?.[1]
      if (!loc) continue
      const { key, locale } = pageOf(loc, locales, defaultLocale)
      const group = groups.get(key) ?? new Map<string, string>()
      group.set(locale, loc)
      groups.set(key, group)
    }
  }
  const out = new Map<string, string>()
  for (const [name, text] of files) {
    out.set(
      name,
      text.replace(urlBlock, (block) => {
        const loc = locOf.exec(block)?.[1]
        if (!loc) return block
        const group = groups.get(pageOf(loc, locales, defaultLocale).key)
        if (!group) return block
        const links = [...locales, 'x-default']
          .map((hreflang) => ({
            hreflang,
            href: group.get(hreflang === 'x-default' ? defaultLocale : hreflang),
          }))
          .filter((link): link is { hreflang: string; href: string } => link.href !== undefined)
          .map(
            (link) =>
              `        <xhtml:link rel="alternate" href="${link.href}" hreflang="${link.hreflang}" />`,
          )
        return `<url>\n        <loc>${loc}</loc>\n${links.join('\n')}\n    </url>`
      }),
    )
  }
  return out
}

/** Removes the sitemaps of other languages from the index. */
export function onlyLocales(index: string, locales: string[]): string {
  return index.replace(/\s*<sitemap>[\s\S]*?<\/sitemap>/g, (block) => {
    const name = /\/__sitemap__\/([^/<]+)\.xml/.exec(block)?.[1]
    return name === undefined || locales.includes(name) ? block : ''
  })
}

/**
 * Removes the previews of the layer. They are a development aid with test pages that have no
 * canonical link and no description, and no site needs them in its image.
 */
export async function removePreviews(publicDir: string): Promise<void> {
  await rm(join(publicDir, 'devtools'), { recursive: true, force: true })
}

/** Corrects the sitemaps in a folder of static files. */
export async function fixSitemaps(
  publicDir: string,
  locales: string[],
  defaultLocale: string,
): Promise<void> {
  const folder = join(publicDir, '__sitemap__')
  const files = new Map<string, string>()
  for (const name of await readdir(folder).catch(() => [] as string[])) {
    const [language] = name.split('.xml')
    if (language !== undefined && locales.includes(language)) {
      files.set(join(folder, name), await readFile(join(folder, name), 'utf8'))
    }
  }
  for (const [name, text] of withAlternates(files, locales, defaultLocale)) await writeFile(name, text)
  // The module writes the index twice: sitemap.xml and sitemap_index.xml.
  for (const name of ['sitemap_index.xml', 'sitemap.xml']) {
    const path = join(publicDir, name)
    const text = await readFile(path, 'utf8').catch(() => undefined)
    if (text !== undefined) await writeFile(path, onlyLocales(text, locales))
  }
}

// SPDX-License-Identifier: Elastic-2.0

import { mkdir, readdir, readFile, writeFile } from 'node:fs/promises'
import { basename, dirname, join, sep } from 'node:path'
import { siteLocales } from '../site.ts'

const excluded = new Set([...siteLocales, 'assets', 'devtools', '200', '404', '500'])

function escapeAttribute(value: string) {
  return value
    .replaceAll('&', '&amp;')
    .replaceAll('"', '&quot;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
}

// Duxt sends folder requests on to the first article. Both its script and its
// fallback refresh use root paths even when Nuxt serves the site below a path.
async function fixFolderRedirect(file: string, base: string) {
  const html = await readFile(file, 'utf8')
  if (!html.startsWith('<!DOCTYPE html><html><head><script>location.replace(')) return
  const corrected = html.replace(
    /(location\.replace\("|content="0; url=)(\/[^"]*)"/g,
    (match, start: string, path: string) => {
      if (path.startsWith(base + '/')) return match
      const prefix = start.startsWith('content')
        ? escapeAttribute(base)
        : JSON.stringify(base).slice(1, -1).replaceAll('<', '\\u003c')
      return start + prefix + path + '"'
    },
  )
  if (corrected !== html) await writeFile(file, corrected)
}

// Nuxt emits the root, folder redirects and published pages as directory indexes.
// Take one snapshot so aliases can never become inputs, even on a second run.
export async function addDefaultLocaleRedirects(root: string, baseURL: string) {
  const base = baseURL.replace(/\/+$/, '')
  for (const file of await readdir(root, { recursive: true })) {
    if (basename(file) !== 'index.html') continue
    if (base) await fixFolderRedirect(join(root, file), base)
    const parts = file.split(sep).slice(0, -1)
    if (parts.some((part) => /^[_.]/.test(part)) || excluded.has(parts[0])) continue

    const route = parts.map(encodeURIComponent).join('/')
    const target = escapeAttribute(`${base}/${route}`)
    const html = `<!DOCTYPE html><html><head><meta http-equiv="refresh" content="0;url=${target}"></head></html>`
    const alias = join(root, siteLocales[0], file)
    await mkdir(dirname(alias), { recursive: true })
    try {
      await writeFile(alias, html, { flag: 'wx' })
    } catch (error) {
      if ((error as NodeJS.ErrnoException).code !== 'EEXIST') throw error
    }
  }
}

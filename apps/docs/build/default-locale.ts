// SPDX-License-Identifier: Elastic-2.0

import { mkdir, readdir, writeFile } from 'node:fs/promises'
import { basename, dirname, join, sep } from 'node:path'
import { siteLocales } from '../site.ts'

const excluded = new Set([...siteLocales, 'assets', 'devtools', '200', '404', '500'])

// Nuxt emits the root, folder redirects and published pages as directory indexes.
// Take one snapshot so aliases can never become inputs, even on a second run.
export async function addDefaultLocaleRedirects(root: string, baseURL: string) {
  const base = baseURL.replace(/\/+$/, '')
  for (const file of await readdir(root, { recursive: true })) {
    if (basename(file) !== 'index.html') continue
    const parts = file.split(sep).slice(0, -1)
    if (parts.some((part) => /^[_.]/.test(part)) || excluded.has(parts[0])) continue

    const route = parts.map(encodeURIComponent).join('/')
    const target = `${base}/${route}`
      .replaceAll('&', '&amp;')
      .replaceAll('"', '&quot;')
      .replaceAll('<', '&lt;')
      .replaceAll('>', '&gt;')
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

// SPDX-License-Identifier: Elastic-2.0

// The checks of docs-i18n as pure functions: both languages have the same pages, every page has
// its front matter, and a translation keeps the structure of its source.
import { readdirSync, readFileSync } from 'node:fs'
import { join, relative, sep } from 'node:path'

/** The front matter every page has. */
export const pageFields = ['title', 'description', 'icon']
/** The front matter of the file of a folder. */
export const folderFields = ['title', 'icon']

export type Problem = string

/** Lists every page and folder file below a directory, as paths with `/`. */
export function listFiles(root: string, skip: (relativePath: string) => boolean = () => false): string[] {
  const out: string[] = []
  const walk = (dir: string) => {
    for (const entry of readdirSync(dir, { withFileTypes: true })) {
      const full = join(dir, entry.name)
      const rel = relative(root, full).split(sep).join('/')
      if (skip(rel)) continue
      if (entry.isDirectory()) walk(full)
      else if (entry.name.endsWith('.md') || entry.name === '.navigation.yml') out.push(rel)
    }
  }
  walk(root)
  return out.sort()
}

/** Reads the top level `key: value` pairs of the front matter. The pages use nothing else. */
export function parseFrontMatter(text: string): Record<string, string> | null {
  const match = /^---\n([\s\S]*?)\n---(\n|$)/.exec(text)
  return match ? parsePairs(match[1]!) : null
}

/** Reads the pairs of a `.navigation.yml`, which has no delimiters. */
export function parsePairs(text: string): Record<string, string> {
  const pairs: Record<string, string> = {}
  for (const line of text.split('\n')) {
    const found = /^([A-Za-z][\w-]*):\s*(.*)$/.exec(line)
    if (found) pairs[found[1]!] = found[2]!.replace(/^(['"])(.*)\1$/, '$2').trim()
  }
  return pairs
}

/** The front matter of one file is complete when every field has a value. */
export function checkFrontMatter(file: string, text: string): Problem[] {
  const isFolder = file.endsWith('.navigation.yml')
  const pairs = isFolder ? parsePairs(text) : parseFrontMatter(text)
  if (!pairs) return [`${file}: no front matter`]
  const fields = isFolder ? folderFields : pageFields
  return fields.filter((field) => !pairs[field]).map((field) => `${file}: front matter lacks ${field}`)
}

/** The internal links of a page without their fragments, in order of appearance. */
export function internalLinks(text: string): string[] {
  const links = [...text.matchAll(/\]\((\/[^)\s]*)\)/g)].map((m) => m[1]!.replace(/#.*$/, ''))
  return links.sort()
}

/** What a translation has to keep: the headings, the code blocks and the links. */
export function structure(text: string): { headings: number; fences: number; links: string[] } {
  let fences = 0
  let headings = 0
  let inFence = false
  for (const line of text.split('\n')) {
    if (/^\s*```/.test(line)) {
      inFence = !inFence
      if (inFence) fences++
    } else if (!inFence && /^#{2,6}\s/.test(line)) {
      headings++
    }
  }
  return { headings, fences, links: internalLinks(text) }
}

/** Compares the file lists of the source language and of the translation. */
export function comparePages(source: string[], translation: string[]): Problem[] {
  const problems: Problem[] = []
  const have = new Set(translation)
  const want = new Set(source)
  for (const file of source) if (!have.has(file)) problems.push(`${file}: missing in the translation`)
  for (const file of translation)
    if (!want.has(file)) problems.push(`${file}: in the translation but not in the source`)
  return problems
}

/** Compares the structure of one page and its translation. */
export function compareStructure(file: string, source: string, translation: string): Problem[] {
  const a = structure(source)
  const b = structure(translation)
  const problems: Problem[] = []
  if (a.headings !== b.headings)
    problems.push(`${file}: ${a.headings} headings in the source, ${b.headings} in the translation`)
  if (a.fences !== b.fences)
    problems.push(`${file}: ${a.fences} code blocks in the source, ${b.fences} in the translation`)
  if (a.links.join('\n') !== b.links.join('\n'))
    problems.push(`${file}: the internal links differ from the source`)
  return problems
}

/** Runs every check on a docs folder whose translation lives in `de`. */
export function checkDocs(docsDir: string, translationDir = 'de'): Problem[] {
  const source = listFiles(docsDir, (rel) => rel === translationDir || rel.startsWith(`${translationDir}/`))
  const translation = listFiles(join(docsDir, translationDir))
  const problems = comparePages(source, translation)
  for (const file of source) {
    const text = readFileSync(join(docsDir, file), 'utf8')
    problems.push(...checkFrontMatter(file, text))
    if (translation.includes(file)) {
      const translated = readFileSync(join(docsDir, translationDir, file), 'utf8')
      problems.push(...checkFrontMatter(`${translationDir}/${file}`, translated))
      if (file.endsWith('.md')) problems.push(...compareStructure(file, text, translated))
    }
  }
  return problems
}

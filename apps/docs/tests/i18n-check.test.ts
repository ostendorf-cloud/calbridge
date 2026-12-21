// SPDX-License-Identifier: Elastic-2.0

import assert from 'node:assert/strict'
import { mkdirSync, mkdtempSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { test } from 'node:test'
import {
  checkDocs,
  checkFrontMatter,
  compareStructure,
  internalLinks,
  parseFrontMatter,
  structure,
} from '../scripts/i18n-check-lib.ts'

const page = (title: string, body = 'Text.', extra = '') =>
  `---\ntitle: ${title}\ndescription: A page.\nicon: lucide:book\n${extra}---\n\n${body}\n`

function docs(files: Record<string, string>): string {
  const dir = mkdtempSync(join(tmpdir(), 'docs-i18n-'))
  for (const [name, text] of Object.entries(files)) {
    const full = join(dir, name)
    mkdirSync(dirname(full), { recursive: true })
    writeFileSync(full, text)
  }
  return dir
}

test('parseFrontMatter reads the top level pairs', () => {
  const pairs = parseFrontMatter(page('One', 'x', 'navigation: false\n'))
  assert.deepEqual(pairs, { title: 'One', description: 'A page.', icon: 'lucide:book', navigation: 'false' })
  assert.equal(parseFrontMatter('no front matter'), null)
})

test('checkFrontMatter names the missing fields', () => {
  assert.deepEqual(checkFrontMatter('a.md', page('A')), [])
  assert.deepEqual(checkFrontMatter('a.md', '---\ntitle: A\n---\n'), [
    'a.md: front matter lacks description',
    'a.md: front matter lacks icon',
  ])
  assert.deepEqual(checkFrontMatter('a.md', 'plain'), ['a.md: no front matter'])
  assert.deepEqual(checkFrontMatter('x/.navigation.yml', 'title: X\nicon: lucide:x\n'), [])
  assert.deepEqual(checkFrontMatter('x/.navigation.yml', 'title: X\n'), [
    'x/.navigation.yml: front matter lacks icon',
  ])
})

test('structure counts headings and code blocks and ignores what is in a code block', () => {
  const text = '## One\n\n```sh\n# not a heading\n```\n\n### Two [a](/x/y#z) [b](/q)\n'
  assert.deepEqual(structure(text), { headings: 2, fences: 1, links: ['/q', '/x/y'] })
  assert.deepEqual(internalLinks('[a](https://example.com) [b](/guides/x#y)'), ['/guides/x'])
})

test('compareStructure finds a lost heading, code block or link', () => {
  const source = '## A\n\n```sh\nx\n```\n\n[l](/a)\n'
  assert.deepEqual(compareStructure('p.md', source, source), [])
  assert.equal(compareStructure('p.md', source, '[l](/a)\n```sh\nx\n```\n').length, 1)
  assert.equal(compareStructure('p.md', source, '## A\n\n[l](/b)\n').length, 2)
})

test('checkDocs passes when both languages match', () => {
  const dir = docs({
    'index.md': page('Home'),
    'guides/.navigation.yml': 'title: Guides\nicon: lucide:book\n',
    'guides/1.a.md': page('A', '## H\n\n[x](/guides/b)'),
    'de/index.md': page('Start'),
    'de/guides/.navigation.yml': 'title: Anleitungen\nicon: lucide:book\n',
    'de/guides/1.a.md': page('A', '## Ü\n\n[x](/guides/b#frag)'),
  })
  assert.deepEqual(checkDocs(dir), [])
})

test('checkDocs reports a missing page, an extra page and an incomplete page', () => {
  const dir = docs({
    'index.md': page('Home'),
    'a.md': page('A'),
    'de/index.md': '---\ntitle: Start\n---\n',
    'de/extra.md': page('Extra'),
  })
  assert.deepEqual(checkDocs(dir).sort(), [
    'a.md: missing in the translation',
    'de/index.md: front matter lacks description',
    'de/index.md: front matter lacks icon',
    'extra.md: in the translation but not in the source',
  ])
})

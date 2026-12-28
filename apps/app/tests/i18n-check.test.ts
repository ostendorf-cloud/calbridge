// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import {
  checkFamilies,
  checkCopy,
  compareLocales,
  findCalledKeys,
  findFixedText,
  findUndefinedKeys,
  findUnused,
  findUsage,
  flatten,
  placeholders,
  pluralForms,
} from '../scripts/i18n-check-lib'

const locale = (name: string, messages: Record<string, string>) => ({ name, messages })

describe('flatten', () => {
  it('joins nested names with dots', () => {
    expect(flatten({ a: { b: 'x', c: { d: 'y' } }, e: 'z' })).toEqual({ 'a.b': 'x', 'a.c.d': 'y', e: 'z' })
  })
})

describe('placeholders and plural forms', () => {
  it('lists the named placeholders', () => {
    expect(placeholders('{count} of {total} for {count}')).toEqual(['count', 'total'])
    expect(placeholders('none')).toEqual([])
  })

  it('counts the plural forms', () => {
    expect(pluralForms('{count} step | {count} steps')).toBe(2)
    expect(pluralForms('one text')).toBe(1)
  })
})

describe('compareLocales', () => {
  const source = locale('en-US', { a: 'A', b: '{count} step | {count} steps' })

  it('passes equal locales', () => {
    expect(
      compareLocales(source, [locale('de-DE', { b: '{count} Schritt | {count} Schritte', a: 'A' })]),
    ).toEqual([])
  })

  it('reports a missing key', () => {
    const findings = compareLocales(source, [locale('de-DE', { a: 'A' })])
    expect(findings).toEqual([{ kind: 'missing', where: 'de-DE', detail: 'b' }])
  })

  it('reports a key the source does not have', () => {
    const findings = compareLocales(source, [
      locale('de-DE', { a: 'A', b: '{count} Schritt | {count} Schritte', c: 'C' }),
    ])
    expect(findings).toEqual([{ kind: 'unknown', where: 'de-DE', detail: 'c' }])
  })

  it('reports an empty text, also in the source', () => {
    const findings = compareLocales(locale('en-US', { a: ' ' }), [locale('de-DE', { a: '' })])
    expect(findings.map((f) => `${f.kind}:${f.where}`)).toEqual(['empty:en-US', 'empty:de-DE'])
  })

  it('reports a placeholder that differs', () => {
    const findings = compareLocales(locale('en-US', { a: 'Last seen {time}' }), [
      locale('de-DE', { a: 'Zuletzt gesehen {zeit}' }),
    ])
    expect(findings).toHaveLength(1)
    expect(findings[0]).toMatchObject({ kind: 'placeholders', where: 'de-DE' })
  })

  it('reports plural forms that differ', () => {
    const findings = compareLocales(locale('en-US', { a: '{count} task | {count} tasks' }), [
      locale('de-DE', { a: '{count} Aufgaben' }),
    ])
    expect(findings).toHaveLength(1)
    expect(findings[0]).toMatchObject({ kind: 'plural', where: 'de-DE' })
  })
})

describe('unused keys', () => {
  const keys = ['nav.inbox', 'task.state.done', 'task.state.new', 'task.priority.low', 'old.key']

  it('finds a key that no code names', () => {
    const usage = findUsage([`t('nav.inbox')`, 'const text = t(`task.state.${state}`)'], keys)
    expect(findUnused(keys, usage).map((f) => f.detail)).toEqual(['task.priority.low', 'old.key'])
  })

  it('sees a key in a template attribute', () => {
    const usage = findUsage([`<A :label="t('old.key')" />`], keys)
    expect(usage.literals.has('old.key')).toBe(true)
  })

  it('sees a family that a helper names', () => {
    const usage = findUsage([`label('task.priority', item.priority)`], keys, ['task.priority'])
    expect(findUnused(keys, usage).map((f) => f.detail)).not.toContain('task.priority.low')
  })
})

describe('keys used in code', () => {
  it('finds the keys of t, te, $t and labelKey', () => {
    const source = [
      `const a = t('one.key')`,
      `if (te("two.key")) {}`,
      `<p>{{ $t('three.key') }}</p>`,
      `{ to: '/x', labelKey: 'four.key' }`,
      `const titles = { a: messageKey('six.key') }`,
      'const b = t(`five.${x}`)',
      `format('not.a.key')`,
    ].join('\n')
    expect(findCalledKeys(source).sort()).toEqual(['four.key', 'one.key', 'six.key', 'three.key', 'two.key'])
  })

  it('reports a key the source locale does not define', () => {
    const findings = findUndefinedKeys('A.vue', `t('one.key') t('two.key')`, new Set(['one.key']))
    expect(findings).toEqual([{ kind: 'undefined-key', where: 'A.vue', detail: 'two.key' }])
  })
})

describe('checkFamilies', () => {
  const family = { prefix: 'task.state', values: ['new', 'done'] }

  it('passes when every value has a text', () => {
    expect(checkFamilies(['task.state.new', 'task.state.done', 'task.state.new.x'], [family])).toEqual([])
  })

  it('fails on a new value without a text', () => {
    const findings = checkFamilies(['task.state.new'], [{ ...family, values: ['new', 'done', 'paused'] }])
    expect(findings.map((f) => f.detail)).toEqual(['no text for done', 'no text for paused'])
  })

  it('fails on a text that no value has, except the allowed extra', () => {
    const keys = ['task.state.new', 'task.state.done', 'task.state.old', 'task.state.unknown']
    const findings = checkFamilies(keys, [{ ...family, extra: ['unknown'] }])
    expect(findings.map((f) => f.detail)).toEqual(['old is not in the contract'])
  })
})

describe('findFixedText', () => {
  const wrap = (template: string) =>
    `<script setup lang="ts"></script>\n<template>\n${template}\n</template>\n`

  it('passes a template that uses keys only', () => {
    const source = wrap(
      `<div><h1>{{ t('a.b') }}</h1><button :aria-label="t('a.c')">{{ n }}</button>{{ label('task.state', s) }}</div>`,
    )
    expect(findFixedText('A.vue', source)).toEqual([])
  })

  it('finds a text node', () => {
    const findings = findFixedText('A.vue', wrap('<p>Hello there</p>'))
    expect(findings).toHaveLength(1)
    expect(findings[0]).toMatchObject({ kind: 'fixed-text', detail: 'Hello there' })
  })

  it('finds a fixed attribute', () => {
    const findings = findFixedText('A.vue', wrap('<button aria-label="Close">x</button>'))
    expect(findings.map((f) => f.detail)).toContain('aria-label="Close"')
  })

  it('finds a string literal in a bound attribute', () => {
    const findings = findFixedText('A.vue', wrap(`<button :aria-label="'Close'">{{ n }}</button>`))
    expect(findings).toHaveLength(1)
    expect(findings[0]?.detail).toContain('Close')
  })

  it('finds a string literal in an interpolation', () => {
    expect(findFixedText('A.vue', wrap(`<p>{{ 'Saved' }}</p>`))).toHaveLength(1)
  })

  it('finds a string literal in a ternary of an interpolation', () => {
    const findings = findFixedText('A.vue', wrap(`<p>{{ open ? 'Open' : t('a.closed') }}</p>`))
    expect(findings).toHaveLength(1)
    expect(findings[0]?.detail).toContain('Open')
  })

  it('allows a literal that is compared', () => {
    const source = wrap(`<p v-if="kind === 'approval'">{{ kind !== 'action' ? t('a.b') : t('a.c') }}</p>`)
    expect(findFixedText('A.vue', source)).toEqual([])
  })

  it('still finds a text next to a comparison', () => {
    const findings = findFixedText('A.vue', wrap(`<p>{{ kind === 'a' ? 'Open' : 'Closed' }}</p>`))
    expect(findings.map((f) => f.detail)).toEqual(["{{ 'Open' }}", "{{ 'Closed' }}"])
  })

  it('allows marks without letters', () => {
    expect(findFixedText('A.vue', wrap('<p>#{{ n }} · {{ m }}</p>'))).toEqual([])
  })
})

describe('product copy', () => {
  const check = (text: string) => checkCopy({ name: 'de-DE', messages: { 'hero.title': text } })
  it.each([
    'calbridge.',
    'Use calbridge!',
    'calbridge-Konto',
    'calbridges Kopien',
    'calbridgekonto',
    'Google/calbridge',
    'iCloud/calbridge sync',
    'https://calbridge.de and calbridge',
    '`calbridge` starts calbridge',
  ])('reports %s', (text) => {
    expect(check(text)).toMatchObject([{ where: 'de-DE: hero.title' }])
  })
  it.each([
    "@:{'app.name'}-Konto",
    'Calbridge.',
    '`calbridge`',
    '__Host-calbridge_session',
    'calbridge_pending_share',
    '@calbridge/theme',
    'ostendorf-cloud/calbridge',
    'github.com/ostendorf-cloud/calbridge/internal/share',
    'https://github.com/ostendorf-cloud/calbridge/blob/main/LICENSE',
    'info@calbridge.de',
    'Source available',
    'promise multitasking',
  ])('allows %s', (text) => {
    expect(check(text)).toEqual([])
  })

  it('leaves developer wording to the landing check', () => {
    expect(check('mise and task build from source')).toEqual([])
  })
})

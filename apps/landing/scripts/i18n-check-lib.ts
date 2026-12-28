// SPDX-License-Identifier: Elastic-2.0

import { parse } from 'vue/compiler-sfc'

// The rules of `task check:landing-i18n`. The runner in check-i18n.ts reads the files.

export type Messages = { [key: string]: string | Messages }

export type FindingKind =
  | 'missing'
  | 'unknown'
  | 'empty'
  | 'placeholders'
  | 'plural'
  | 'unused'
  | 'undefined-key'
  | 'family'
  | 'fixed-text'
  | 'copy'

export interface Finding {
  kind: FindingKind
  where: string
  detail: string
}

/** Flattens a nested message file to dotted keys and their text. */
export function flatten(messages: Messages, prefix = ''): Record<string, string> {
  const result: Record<string, string> = {}
  for (const [name, value] of Object.entries(messages)) {
    const key = prefix ? `${prefix}.${name}` : name
    if (typeof value === 'string') result[key] = value
    else Object.assign(result, flatten(value, key))
  }
  return result
}

/** The named placeholders of a message, sorted: `{count}`, `{time}`. */
export function placeholders(text: string): string[] {
  return [...new Set([...text.matchAll(/\{(\w+)\}/g)].map((match) => match[1] ?? ''))].sort()
}

/** The number of plural forms of a message: forms are separated by `|`. */
export function pluralForms(text: string): number {
  return text.split('|').length
}

export interface Locale {
  name: string
  messages: Record<string, string>
}

/**
 * Every locale needs every key of the source locale and no other key. A text
 * is not empty, and has the same placeholders and the same plural forms as the
 * source.
 */
export function compareLocales(source: Locale, others: Locale[]): Finding[] {
  const findings: Finding[] = []
  for (const locale of [source, ...others]) {
    for (const [key, text] of Object.entries(locale.messages)) {
      if (text.trim() === '') findings.push({ kind: 'empty', where: locale.name, detail: key })
    }
  }
  for (const other of others) {
    for (const [key, sourceText] of Object.entries(source.messages)) {
      const text = other.messages[key]
      if (text === undefined) {
        findings.push({ kind: 'missing', where: other.name, detail: key })
        continue
      }
      const want = placeholders(sourceText).join(', ')
      const have = placeholders(text).join(', ')
      if (want !== have) {
        findings.push({
          kind: 'placeholders',
          where: other.name,
          detail: `${key}: {${have}} instead of {${want}}`,
        })
      }
      if (pluralForms(sourceText) !== pluralForms(text)) {
        findings.push({
          kind: 'plural',
          where: other.name,
          detail: `${key}: ${pluralForms(text)} forms instead of ${pluralForms(sourceText)}`,
        })
      }
    }
    for (const key of Object.keys(other.messages)) {
      if (!(key in source.messages)) findings.push({ kind: 'unknown', where: other.name, detail: key })
    }
  }
  return findings
}

export interface Usage {
  /** Keys written as a plain string literal anywhere in the code. */
  literals: Set<string>
  /** Prefixes of keys built with a template literal, for example `task.state.`. */
  prefixes: Set<string>
}

/**
 * Finds the keys the code refers to. A key counts as used when it appears as a
 * string literal, or when a template literal starts with its prefix, or when
 * the prefix of its family appears as a string literal (`label('task.state', x)`).
 */
export function findUsage(sources: string[], knownKeys: string[], familyPrefixes: string[] = []): Usage {
  const literals = new Set<string>()
  const prefixes = new Set<string>()
  for (const source of sources) {
    for (const key of knownKeys) {
      if (source.includes(`'${key}'`) || source.includes(`"${key}"`) || source.includes(`\`${key}\``)) {
        literals.add(key)
      }
    }
    for (const match of source.matchAll(/`([A-Za-z0-9_.-]*\.)\$\{/g)) {
      prefixes.add(match[1] ?? '')
    }
    for (const family of familyPrefixes) {
      if (source.includes(`'${family}'`) || source.includes(`"${family}"`)) prefixes.add(`${family}.`)
    }
  }
  return { literals, prefixes }
}

export function findUnused(keys: string[], usage: Usage): Finding[] {
  return keys
    .filter(
      (key) => !usage.literals.has(key) && ![...usage.prefixes].some((prefix) => key.startsWith(prefix)),
    )
    .map((key) => ({ kind: 'unused' as const, where: 'en-US', detail: key }))
}

/** The keys a call such as `t('a.b')`, `te('a.b')`, `messageKey('a.b')` or an entry `labelKey: 'a.b'` names. */
export function findCalledKeys(source: string): string[] {
  const keys = new Set<string>()
  const call = /(?:\$t|(?<![\w$.])(?:t|te|tm|rt|messageKey))\(\s*(['"`])([^'"`$\\\n]+)\1/g
  const entry = /\blabelKey:\s*(['"`])([^'"`$\\\n]+)\1/g
  for (const pattern of [call, entry]) {
    for (const match of source.matchAll(pattern)) keys.add(match[2] ?? '')
  }
  return [...keys]
}

/** A key that the code uses and the source locale does not define. */
export function findUndefinedKeys(file: string, source: string, definedKeys: Set<string>): Finding[] {
  return findCalledKeys(source)
    .filter((key) => !definedKeys.has(key))
    .map((key) => ({ kind: 'undefined-key' as const, where: file, detail: key }))
}

export interface Family {
  prefix: string
  values: readonly string[]
  /** Keys of the family that are not a value of the enum. */
  extra?: readonly string[]
}

/** Every value of an enum of the contract has a text, and no text is left over. */
export function checkFamilies(keys: string[], families: Family[]): Finding[] {
  const findings: Finding[] = []
  for (const family of families) {
    const head = `${family.prefix}.`
    const children = new Set(
      keys
        .filter((key) => key.startsWith(head) && !key.slice(head.length).includes('.'))
        .map((key) => key.slice(head.length)),
    )
    const allowed = new Set([...family.values, ...(family.extra ?? [])])
    for (const value of family.values) {
      if (!children.has(value))
        findings.push({ kind: 'family', where: family.prefix, detail: `no text for ${value}` })
    }
    for (const child of children) {
      if (!allowed.has(child)) {
        findings.push({ kind: 'family', where: family.prefix, detail: `${child} is not in the contract` })
      }
    }
  }
  return findings
}

const textAttributes = new Set(['aria-label', 'aria-description', 'title', 'placeholder', 'alt', 'label'])
const hasLetter = /\p{L}/u
// A call of t(), te() or label() with a key or a family is not fixed text. Its literal is removed before the search.
const keyCall = /(?:\$t|(?<![\w$.])(?:t|te|label))\(\s*(['"`])(?:(?!\1).)*\1/gs
// A literal that is compared is a value of the program, not a text: `kind === 'approval'`.
const comparison = /(?:[=!]==?\s*(['"`])(?:(?!\1).)*\1|(['"`])(?:(?!\2).)*\2\s*[=!]==?)/gs
const literal = /(['"`])((?:\\.|(?!\1)[^\\])*)\1/gs

/** String literals with letters in an expression, outside the key of a t() call. */
export function fixedLiterals(expression: string): string[] {
  const rest = expression.replace(keyCall, '').replace(comparison, '')
  return [...rest.matchAll(literal)].map((match) => match[2] ?? '').filter((text) => hasLetter.test(text))
}

interface TemplateNode {
  type: number
  content?: string | { content?: string }
  props?: {
    type: number
    name: string
    arg?: { content?: string }
    exp?: { content?: string }
    value?: { content: string }
  }[]
  children?: TemplateNode[]
  loc: { start: { line: number } }
}

/**
 * Finds visible text in a template that is not a message key: a text node, a
 * static or bound attribute that carries text, and a string literal in an
 * interpolation, also in a ternary.
 */
export function findFixedText(file: string, source: string): Finding[] {
  const { descriptor } = parse(source, { filename: file })
  const root = descriptor.template?.ast as TemplateNode | null | undefined
  if (!root) return []
  const findings: Finding[] = []
  const add = (line: number, detail: string) =>
    findings.push({ kind: 'fixed-text', where: `${file}:${line}`, detail })

  const visit = (node: TemplateNode) => {
    const line = node.loc.start.line
    if (node.type === 2 && typeof node.content === 'string') {
      const text = node.content.trim()
      if (hasLetter.test(text)) add(line, text)
    }
    if (node.type === 5 && node.content && typeof node.content !== 'string') {
      for (const text of fixedLiterals(node.content.content ?? '')) add(line, `{{ '${text}' }}`)
    }
    if (node.type === 1) {
      for (const prop of node.props ?? []) {
        if (
          prop.type === 6 &&
          textAttributes.has(prop.name) &&
          prop.value &&
          hasLetter.test(prop.value.content)
        ) {
          add(line, `${prop.name}="${prop.value.content}"`)
        }
        if (
          prop.type === 7 &&
          prop.name === 'bind' &&
          prop.arg?.content &&
          textAttributes.has(prop.arg.content)
        ) {
          for (const text of fixedLiterals(prop.exp?.content ?? ''))
            add(line, `:${prop.arg.content}="'${text}'"`)
        }
      }
    }
    for (const child of node.children ?? []) visit(child)
  }
  visit(root)
  return findings
}

function hasBuildInstructions(sentence: string): boolean {
  const english = /\b(?:build(?:ing)?|built|compil(?:e|ing|ed))\b/i
  const source = /\b(?:from\s+(?:the\s+)?source(?!\s+calendars?\b)|source\s+code)\b/i
  const german = /\b(?:bauen|baue?|gebaut\w*|kompilier\w*)\b/i
  const code = /\bquell(?:codes?|text(?:e[nrs]?|s)?)\b/i
  return (
    (english.test(sentence) && source.test(sentence)) ||
    (code.test(sentence) && (german.test(sentence) || /\berstell\w*\b/i.test(sentence))) ||
    (/\baus\s+(?:den\s+)?quellen\b/i.test(sentence) && german.test(sentence))
  )
}

// Remove technical spans individually so prose next to a link or command is still checked.
export function checkCopy(locale: Locale): Finding[] {
  const findings: Finding[] = []
  for (const [key, value] of Object.entries(locale.messages)) {
    const where = `${locale.name}: ${key}`
    const prose = value.replace(/https?:\/\/[^\s<>()]+/g, ' ')
    const text = prose
      .replace(/[\w.+-]+@[\w.-]+|\b(?:[\w-]+\.)*calbridge\.de\b/g, ' ')
      .replace(/@calbridge\/[\w-]+|\bostendorf-cloud\/calbridge\b/g, ' ')
      .replace(/`calbridge(?:-server)?(?: [^`]+)?`/g, ' ')
    if (/\bcalbridge(?!_)/.test(text)) {
      findings.push({ kind: 'copy', where, detail: 'Use Calbridge for the product name.' })
    }

    const tools = /\b(?:mise|task)\b/i
    if (tools.test(prose) || prose.split(/[.!?](?=\s|$)/).some(hasBuildInstructions)) {
      findings.push({ kind: 'copy', where, detail: 'Keep developer instructions off the landing page.' })
    }
  }
  return findings
}

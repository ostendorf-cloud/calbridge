// SPDX-License-Identifier: Elastic-2.0

// `task check:app-i18n`: the message files agree with each other, with the code and with the contract.
import { readdir, readFile } from 'node:fs/promises'
import { join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'
import * as contract from '@calbridge/api-client/enums'
import {
  checkFamilies,
  checkCopy,
  compareLocales,
  findFixedText,
  findUndefinedKeys,
  findUnused,
  findUsage,
  flatten,
  type Family,
  type Finding,
  type FindingKind,
  type Locale,
  type Messages,
} from './i18n-check-lib.ts'

import brand from '../shared/brand.json' with { type: 'json' }

const root = fileURLToPath(new URL('..', import.meta.url))
const sourceLocale = 'en-US'
const localeDir = join(root, 'i18n', 'locales')

// Message families with one text per value of an enum of the contract.
const families: Family[] = [
  { prefix: 'errors.code', values: contract.errorCodes, extra: ['unknown'] },
  { prefix: 'errors.field', values: contract.fieldErrorCodes, extra: ['unknown'] },
  { prefix: 'errors.limit', values: contract.shareLimits },
  { prefix: 'signInError', values: contract.signInFailures, extra: ['unknown'] },
  { prefix: 'share.level', values: contract.shareLevels },
  { prefix: 'share.state', values: contract.shareStates },
  { prefix: 'settings.linkError', values: contract.linkFailures, extra: ['unknown'] },
  { prefix: 'settings.identityProvider', values: contract.identityKinds },
  { prefix: 'grants.connectError', values: contract.connectFailures, extra: ['unknown'] },
  { prefix: 'grants.provider', values: contract.grantProviders },
  { prefix: 'grants.status', values: contract.grantStatuses },
  { prefix: 'grants.reason', values: contract.grantStatusReasons, extra: ['unknown'] },
  { prefix: 'connections.level', values: contract.connectionLevels },
  { prefix: 'connections.action', values: contract.connectionRuleActions },
  { prefix: 'connections.provider', values: contract.grantProviders },
  { prefix: 'connections.grantStatus', values: contract.grantStatuses },
  { prefix: 'connections.role', values: contract.grantCalendarRoles },
  { prefix: 'connections.health', values: ['ok', 'syncing', 'needs_attention', 'paused', 'ending'] },
]

async function walk(dir: string): Promise<string[]> {
  const files: string[] = []
  for (const entry of await readdir(dir, { withFileTypes: true })) {
    const path = join(dir, entry.name)
    if (entry.isDirectory()) files.push(...(await walk(path)))
    else files.push(path)
  }
  return files
}

const localeFiles = (await readdir(localeDir)).filter((name) => name.endsWith('.json')).sort()
const locales: Locale[] = []
for (const file of localeFiles) {
  const messages = JSON.parse(await readFile(join(localeDir, file), 'utf8')) as Messages
  locales.push({ name: file.replace(/\.json$/, ''), messages: flatten({ ...brand, ...messages }) })
}

const source = locales.find((locale) => locale.name === sourceLocale)
if (!source) {
  console.error(`The source locale ${sourceLocale} is missing in ${relative(root, localeDir)}.`)
  process.exit(1)
}
const sourceKeys = Object.keys(source.messages)

const codeFiles = (await walk(join(root, 'app'))).filter((file) => /\.(vue|ts)$/.test(file))
const sources = await Promise.all(codeFiles.map((file) => readFile(file, 'utf8')))

const usage = findUsage(
  sources,
  sourceKeys,
  families.map((family) => family.prefix),
)
const findings: Finding[] = [
  ...locales.flatMap(checkCopy),
  ...compareLocales(
    source,
    locales.filter((locale) => locale !== source),
  ),
  ...findUnused(sourceKeys, usage),
  ...checkFamilies(sourceKeys, families),
]
const defined = new Set(sourceKeys)
codeFiles.forEach((file, index) => {
  const text = sources[index] ?? ''
  const name = relative(root, file)
  findings.push(...findUndefinedKeys(name, text, defined))
  if (file.endsWith('.vue')) findings.push(...findFixedText(name, text))
})

const titles: Record<FindingKind, string> = {
  copy: 'Product copy',
  missing: 'Missing key',
  unknown: 'Key not in the source locale',
  empty: 'Empty text',
  placeholders: 'Placeholders differ',
  plural: 'Plural forms differ',
  unused: 'Unused key',
  'undefined-key': 'Key used in code but not defined',
  family: 'Value of the contract',
  'fixed-text': 'Fixed text in a template',
}
for (const finding of findings) {
  console.error(`${titles[finding.kind]}: ${finding.where}: ${finding.detail}`)
}
if (findings.length > 0) {
  console.error(`${findings.length} finding(s).`)
  process.exit(1)
}
console.log(`i18n is consistent: ${sourceKeys.length} keys in ${locales.length} locales.`)

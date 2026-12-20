// SPDX-License-Identifier: Elastic-2.0

// docs-i18n: both languages have the same pages, the front matter is complete and a translation
// keeps the structure of its source. Run it from apps/docs: node scripts/check-i18n.ts
import { fileURLToPath } from 'node:url'
import { checkDocs } from './i18n-check-lib.ts'

const docsDir = fileURLToPath(new URL('../../../docs', import.meta.url))
const problems = checkDocs(docsDir)

if (problems.length > 0) {
  for (const problem of problems) console.error(`docs-i18n: ${problem}`)
  process.exit(1)
}
console.log('docs-i18n: both languages have the same pages and the front matter is complete')

// SPDX-License-Identifier: Elastic-2.0

// docs-links: no broken internal link or anchor. It runs the report of duxt, which checks every
// link the way the theme resolves it, and fails on every error and on every warning. A warning
// of duxt is a broken link, a page without a title or description, or a generated section that
// could not be read. Run it from apps/docs after a build: node scripts/check-links.ts
import { execFileSync } from 'node:child_process'
import { fileURLToPath } from 'node:url'

interface Report {
  pages?: unknown[]
  findings: { errors: string[]; warnings: string[] }
}

// The command of the layer, which the package manager links into the app as a direct dependency.
const bin = fileURLToPath(new URL('../node_modules/@kirchdev/duxt/bin/duxt.mjs', import.meta.url))

let output: string
try {
  output = execFileSync(process.execPath, [bin, 'report', '--json'], {
    encoding: 'utf8',
    maxBuffer: 64 << 20,
  })
} catch (error) {
  // The report exits with 1 when the documentation has errors, and still prints them.
  output = (error as { stdout?: string }).stdout ?? ''
  if (!output) throw error
}

const report = JSON.parse(output) as Report
const problems = [...report.findings.errors, ...report.findings.warnings]

if (!report.pages || report.pages.length === 0) {
  console.error('docs-links: the report has no pages. Build the site first: task build:docs')
  process.exit(1)
}
if (problems.length > 0) {
  for (const problem of problems) console.error(`docs-links: ${problem}`)
  process.exit(1)
}
console.log(`docs-links: ${report.pages.length} pages, no broken link, no missing title or description`)

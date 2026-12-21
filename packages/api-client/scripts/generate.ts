// SPDX-License-Identifier: Elastic-2.0

// Generates `src/schema.d.ts` from `api/openapi.yaml`.
// `--check` writes nothing and exits non-zero when the file is stale.
import { readFile, writeFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import openapiTS, { astToString } from 'openapi-typescript'

const source = new URL('../../../api/openapi.yaml', import.meta.url)
const target = new URL('../src/schema.d.ts', import.meta.url)

const header = '// Generated from api/openapi.yaml by `task generate`. Do not edit.\n\n'
const output = header + astToString(await openapiTS(source))

if (process.argv.includes('--check')) {
  let current = ''
  try {
    current = await readFile(target, 'utf8')
  } catch {
    current = ''
  }
  if (current !== output) {
    console.error(`${fileURLToPath(target)} is stale. Run \`task generate\`.`)
    process.exit(1)
  }
  console.log('The generated API client is current.')
} else {
  await writeFile(target, output)
  console.log(`Wrote ${fileURLToPath(target)}`)
}

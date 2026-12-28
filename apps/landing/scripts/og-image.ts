// SPDX-License-Identifier: Elastic-2.0

import { mkdir, writeFile } from 'node:fs/promises'
import { artwork, root } from './artwork.ts'

for (const [path, content] of await artwork()) {
  const target = new URL(path, root)
  await mkdir(new URL('.', target), { recursive: true })
  await writeFile(target, content)
  console.log(path)
}

// SPDX-License-Identifier: Elastic-2.0

import { readFile, stat } from 'node:fs/promises'
import { createServer } from 'node:http'
import { extname, join, resolve, sep } from 'node:path'

const root = resolve('.output/public')
const types: Record<string, string> = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript',
  '.mjs': 'text/javascript',
  '.css': 'text/css',
  '.json': 'application/json',
  '.svg': 'image/svg+xml',
  '.woff2': 'font/woff2',
  '.wasm': 'application/wasm',
}

createServer(async (request, response) => {
  try {
    const path = decodeURIComponent(new URL(request.url!, 'http://localhost').pathname)
    let file = resolve(root, '.' + path)
    if (file !== root && !file.startsWith(root + sep)) throw new Error('Outside the export')
    if ((await stat(file)).isDirectory()) file = join(file, 'index.html')
    const body = await readFile(file)
    response.writeHead(200, { 'Content-Type': types[extname(file)] ?? 'application/octet-stream' })
    response.end(body)
  } catch {
    response.writeHead(404).end()
  }
}).listen(Number(process.env.E2E_DOCS_PORT), '127.0.0.1')

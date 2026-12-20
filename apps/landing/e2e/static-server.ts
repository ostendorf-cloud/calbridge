// SPDX-License-Identifier: Elastic-2.0

// Serves the static build for the browser tests the way the file server of the image does in the
// mode site: a path that is no file and no directory with an index.html answers 404 with the page
// 404.html. The image and its policy are tested by `task check:image-run`.
//
// With E2E_EMPTY_LEGAL=1 it also does what the file server does for an empty setting: an element
// whose data-ss-any attribute names the address of the imprint or the privacy policy is removed
// from the HTML, and so is a nav whose addresses are all removed. The page marks those elements
// for that purpose, and the test proves the marks.
import { createServer } from 'node:http'
import { readFile, stat } from 'node:fs/promises'
import { extname, join, normalize } from 'node:path'
import { fileURLToPath } from 'node:url'

const port = Number(process.env.E2E_LANDING_PORT ?? 4273)
const root = fileURLToPath(new URL('../.output/public', import.meta.url))

const emptyLegal = process.env.E2E_EMPTY_LEGAL === '1'
const legalAddresses = ['https://simon-ostendorf.de/imprint', 'https://simon-ostendorf.de/privacy']

function removeLegal(html: string): string {
  let result = html
  for (const address of legalAddresses) {
    result = result.replace(new RegExp(`<li[^>]*data-ss-any="${address}"[^>]*>[\\s\\S]*?</li>`, 'g'), '')
  }
  return result.replace(
    /<nav[^>]*data-ss-any="https:\/\/simon-ostendorf\.de\/[a-z]+ [^"]*"[^>]*>(?:\s|<!--[\s\S]*?-->)*<ul[^>]*>(?:\s|<!--[\s\S]*?-->)*<\/ul>(?:\s|<!--[\s\S]*?-->)*<\/nav>/g,
    '',
  )
}

const types: Record<string, string> = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.webp': 'image/webp',
  '.txt': 'text/plain; charset=utf-8',
  '.xml': 'application/xml',
}

async function find(pathname: string): Promise<string | null> {
  const clean = normalize(decodeURIComponent(pathname)).replace(/^(\.\.[/\\])+/, '')
  for (const candidate of [join(root, clean), join(root, clean, 'index.html')]) {
    if (!candidate.startsWith(root)) continue
    try {
      if ((await stat(candidate)).isFile()) return candidate
    } catch {
      // Try the next candidate.
    }
  }
  return null
}

createServer(async (request, response) => {
  const url = new URL(request.url ?? '/', `http://127.0.0.1:${port}`)
  const file = await find(url.pathname)
  const status = file ? 200 : 404
  const path = file ?? join(root, '404.html')
  response.writeHead(status, { 'Content-Type': types[extname(path)] ?? 'application/octet-stream' })
  const body = await readFile(path)
  response.end(emptyLegal && extname(path) === '.html' ? removeLegal(body.toString('utf8')) : body)
}).listen(port, '127.0.0.1', () => {
  console.log(`Landing page on http://127.0.0.1:${port}`)
})

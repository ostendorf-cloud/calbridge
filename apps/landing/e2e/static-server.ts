// SPDX-License-Identifier: Elastic-2.0

// Serves the build of the image for the browser tests, like static-server: it writes addresses into
// the files in place of the placeholders of build/landing/build.env, and it sends a
// Content-Security-Policy that allows inline scripts and style elements only by their hash. The
// image and the policy of static-server are tested by `task check:image-run`.
import { createHash } from 'node:crypto'
import { createServer } from 'node:http'
import { readFile, stat } from 'node:fs/promises'
import { extname, join, normalize } from 'node:path'
import { fileURLToPath } from 'node:url'

const port = Number(process.env.E2E_LANDING_PORT)
const root = fileURLToPath(new URL('../.output/public', import.meta.url))

// A second server of the suite runs without the legal addresses and the operator, as a container
// does that has none set.
const bare = process.env.E2E_LANDING_BARE === '1'

// A third server has an operator, but its site does not pass through Cloudflare.
const direct = process.env.E2E_LANDING_DIRECT === '1'

// The longer placeholder first: it holds the shorter one.
const settings: [string, string][] = [
  ['https://__ss_origin__.invalid/__ss_base__', 'https://calbridge.de'],
  ['https://__ss_docs_url__.invalid', 'https://docs.calbridge.de'],
  ['https://__ss_repository_url__.invalid', 'https://github.com/ostendorf-cloud/calbridge'],
  ['https://__ss_imprint_url__.invalid', bare ? '' : 'https://example.com/imprint'],
  ['https://__ss_privacy_url__.invalid', bare ? '' : 'https://example.com/privacy'],
]

// The operator, the privacy switches and the days of the backups of the legal pages, all invented.
// The bare server has none.
const values: Record<string, string> = {
  operator_name: 'Example Operator',
  operator_street: 'Example Street 1',
  operator_postal_code: '12345',
  operator_city: 'Example City',
  operator_email: 'legal@example.com',
  operator_country: 'Exampleland',
  operator_phone: '+49 30 000000',
  operator_representative: 'Example Representative',
  operator_register: 'Example Register 1',
  operator_vat_id: 'DE000000000',
  operator_content_responsible: 'Example Editor',
  operator_data_protection: 'privacy@example.com',
  privacy_self_hosting: 'on',
  privacy_hetzner_hosting: 'on',
  privacy_cloudflare: direct ? '' : 'on',
  privacy_hetzner_mail: 'on',
  privacy_hetzner_database_backup_days: '30',
}
// What is left has no value, such as the sitemap of the documentation.
const fill = (text: string) =>
  text.replace(/https:\/\/__ss_([a-z_]+?)__\.invalid/g, (_, name: string) =>
    bare ? '' : (values[name] ?? ''),
  )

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

// As static-server does with data-ss-operator and data-ss-any: a legal page without the required
// values loses the elements that hold its text, and a block whose switch is off leaves the page. An
// element may hold others of its name, so the closing tags count.
function removeIncomplete(html: string): string {
  const open = /<(p|div)\b[^>]*\sdata-ss-(?:operator|any)="\s*"[^>]*>/.exec(html)
  if (!open) return html
  const tags = new RegExp(`<(/?)${open[1]}\\b[^>]*>`, 'g')
  tags.lastIndex = open.index
  let depth = 0
  for (let tag = tags.exec(html); tag; tag = tags.exec(html)) {
    depth += tag[1] ? -1 : 1
    if (depth === 0) return removeIncomplete(html.slice(0, open.index) + html.slice(tags.lastIndex))
  }
  throw new Error(`no end of <${open[1]}> with an empty value`)
}

function policy(html: string): string {
  const hash = (text: string) => `'sha256-${createHash('sha256').update(text).digest('base64')}'`
  const scripts = [...html.matchAll(/<script(?![^>]*\ssrc=)([^>]*)>([\s\S]*?)<\/script>/g)]
    .filter((match) => !match[1]!.includes('application/'))
    .map((match) => hash(match[2]!))
  const styles = [...html.matchAll(/<style[^>]*>([\s\S]*?)<\/style>/g)].map((match) => hash(match[1]!))
  return [
    "default-src 'self'",
    `script-src 'self' ${scripts.join(' ')}`,
    `style-src 'self' ${styles.join(' ')}`,
    "style-src-attr 'unsafe-inline'",
    "img-src 'self' data:",
    "frame-ancestors 'none'",
  ].join('; ')
}

createServer(async (request, response) => {
  const url = new URL(request.url ?? '/', `http://127.0.0.1:${port}`)
  const base = url.pathname.startsWith('/site/') ? '/site' : ''
  const file = await find(url.pathname.slice(base.length))
  const path = file ?? join(root, '404.html')
  let content: Buffer | string = await readFile(path)
  if (['.html', '.js', '.css', '.json', '.txt', '.xml'].includes(extname(path))) {
    content = fill(
      settings
        .reduce((text, [from, to]) => text.replaceAll(from, to), content.toString())
        .replaceAll('/__ss_base__', base),
    )
    // As static-server does: an element whose addresses are all empty leaves the page, and so does
    // a line of robots.txt without its address.
    content = content
      .replace(/<(li|nav)\b[^>]*\sdata-ss-any="\s*"[^>]*>[\s\S]*?<\/\1>/g, '')
      .replace(/^Sitemap: \n/gm, '')
    if (extname(path) === '.html') content = removeIncomplete(content)
  }
  response.writeHead(file ? 200 : 404, {
    'Content-Type': types[extname(path)] ?? 'application/octet-stream',
    ...(extname(path) === '.html' ? { 'Content-Security-Policy': policy(content.toString()) } : {}),
  })
  response.end(content)
}).listen(port, '127.0.0.1', () => {
  console.log(`Landing page on http://127.0.0.1:${port}`)
})

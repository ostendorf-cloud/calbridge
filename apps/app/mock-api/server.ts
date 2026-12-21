// SPDX-License-Identifier: Elastic-2.0

import { createServer, type IncomingMessage, type ServerResponse } from 'node:http'
import { readFile, stat } from 'node:fs/promises'
import { extname, join, normalize, resolve } from 'node:path'
import type { Schemas } from '@calbridge/api-client'
import { changingConnectionId, failingConnectionId, makeConnections, makeGrants, me } from './fixtures.ts'

// A small stand-in for the API while the routes of the connections answer 501. It serves the
// fixtures with the types of the contract, so the app uses the generated client unchanged and
// moves to the real API by the address in /config.json. Never ships: it only runs in `task dev:mock`
// and in the browser tests.

const port = Number(process.env.MOCK_API_PORT ?? 8081)
// With a directory, the server also serves the built app from it, with the shell for every path that
// is no file, and a /config.json that points at itself. The browser tests use this: app and API
// share one origin, so no cookie or CORS setting is involved.
const staticDir = process.env.MOCK_STATIC_DIR ? resolve(process.env.MOCK_STATIC_DIR) : null

const types: Record<string, string> = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.mjs': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.ico': 'image/x-icon',
  '.woff2': 'font/woff2',
  '.txt': 'text/plain; charset=utf-8',
}

async function serveStatic(pathname: string, res: ServerResponse) {
  if (staticDir === null) return false
  const clean = normalize(decodeURIComponent(pathname)).replace(/^(\.\.[/\\])+/, '')
  for (const candidate of [
    join(staticDir, clean),
    join(staticDir, clean, 'index.html'),
    join(staticDir, 'index.html'),
  ]) {
    if (!candidate.startsWith(staticDir)) continue
    try {
      if (!(await stat(candidate)).isFile()) continue
      const content = await readFile(candidate)
      res.writeHead(200, { 'Content-Type': types[extname(candidate)] ?? 'application/octet-stream' })
      res.end(content)
      return true
    } catch {
      // Try the next candidate.
    }
  }
  return false
}

let grants = makeGrants()
let connections = makeConnections()
let listReads = 0

function reset() {
  grants = makeGrants()
  connections = makeConnections()
  listReads = 0
}

const connectionLevels = ['busy', 'title', 'details']
const ruleActions = ['skip', 'busy', 'title', 'details']

function summary(connection: Schemas['ConnectionDetail']): Schemas['Connection'] {
  const { rules: _rules, ...rest } = connection
  return rest
}

function problem(
  status: number,
  code: Schemas['ErrorCode'],
  title: string,
): { status: number; body: Schemas['Problem'] } {
  return { status, body: { type: 'about:blank', title, status, code } }
}

function send(res: ServerResponse, status: number, body: unknown, problemType = false) {
  res.writeHead(status, {
    'Content-Type': problemType ? 'application/problem+json' : 'application/json',
    'Cache-Control': 'no-store',
  })
  res.end(JSON.stringify(body))
}

function sendProblem(res: ServerResponse, p: ReturnType<typeof problem>) {
  send(res, p.status, p.body, true)
}

async function readJson(req: IncomingMessage): Promise<unknown> {
  const chunks: Buffer[] = []
  for await (const chunk of req) chunks.push(chunk as Buffer)
  try {
    return JSON.parse(Buffer.concat(chunks).toString('utf8'))
  } catch {
    return undefined
  }
}

function validUpdate(body: unknown): body is Schemas['ConnectionUpdate'] {
  if (typeof body !== 'object' || body === null) return false
  const b = body as Record<string, unknown>
  if (b.level !== undefined && !connectionLevels.includes(String(b.level))) return false
  if (b.max_level !== undefined && !connectionLevels.includes(String(b.max_level))) return false
  if (b.rules !== undefined) {
    if (!Array.isArray(b.rules)) return false
    for (const rule of b.rules as Record<string, unknown>[]) {
      if (!ruleActions.includes(String(rule.action))) return false
      const match = rule.match as Record<string, unknown> | undefined
      if (typeof match !== 'object' || match === null || Object.keys(match).length === 0) return false
    }
  }
  return true
}

let nextRule = 900

async function handle(req: IncomingMessage, res: ServerResponse) {
  const origin = req.headers.origin
  if (origin) {
    res.setHeader('Access-Control-Allow-Origin', origin)
    res.setHeader('Access-Control-Allow-Credentials', 'true')
    res.setHeader('Access-Control-Allow-Methods', 'GET, POST, PATCH, OPTIONS')
    res.setHeader('Access-Control-Allow-Headers', 'Content-Type')
    res.setHeader('Vary', 'Origin')
  }
  if (req.method === 'OPTIONS') {
    res.writeHead(204)
    res.end()
    return
  }
  const url = new URL(req.url ?? '/', 'http://mock')
  const path = url.pathname

  if (req.method === 'POST' && path === '/__mock/reset') {
    reset()
    send(res, 200, { status: 'ok' })
    return
  }
  if (req.method === 'GET' && path === '/config.json' && staticDir !== null) {
    const origin = `http://${req.headers.host ?? `127.0.0.1:${port}`}`
    send(res, 200, {
      api_url: origin,
      imprint_url: 'https://simon-ostendorf.de/imprint',
      privacy_url: 'https://simon-ostendorf.de/privacy',
    })
    return
  }
  if (req.method === 'GET' && path === '/healthz') {
    send(res, 200, { status: 'ok' })
    return
  }
  if (req.method === 'GET' && path === '/v1/me') {
    send(res, 200, me)
    return
  }
  if (req.method === 'GET' && path === '/v1/grants') {
    send(res, 200, { items: grants })
    return
  }
  if (req.method === 'GET' && path === '/v1/connections') {
    listReads += 1
    // From the second read on, the changing connection reports copies that need attention.
    const items = connections.map((connection) => {
      const out = summary(connection)
      if (connection.id === changingConnectionId && listReads >= 2) {
        out.status = { ...out.status, copies_needs_attention: 3 }
      }
      return out
    })
    send(res, 200, { items, next_cursor: null })
    return
  }
  const match = /^\/v1\/connections\/([^/]+)$/.exec(path)
  if (match) {
    const connection = connections.find((c) => c.id === match[1])
    if (!connection) {
      sendProblem(res, problem(404, 'not_found', 'The resource does not exist'))
      return
    }
    if (req.method === 'GET') {
      send(res, 200, connection)
      return
    }
    if (req.method === 'PATCH') {
      const body = await readJson(req)
      if (!validUpdate(body)) {
        sendProblem(res, problem(400, 'validation_failed', 'The request is not valid'))
        return
      }
      if (connection.id === failingConnectionId) {
        sendProblem(res, problem(500, 'internal', 'The server failed to handle the request'))
        return
      }
      if (connection.state === 'ending') {
        sendProblem(res, problem(409, 'invalid_state', 'The action is not valid in the current state'))
        return
      }
      if (body.level !== undefined) connection.level = body.level
      if (body.max_level !== undefined) connection.max_level = body.max_level
      if (body.rules !== undefined) {
        connection.rules = body.rules.map((rule, position) => ({
          id: rule.id ?? `0197f2a0-0000-7000-8000-${String((nextRule += 1)).padStart(12, '0')}`,
          position,
          match: rule.match,
          action: rule.action,
        }))
      }
      connection.updated_at = new Date().toISOString()
      send(res, 200, connection)
      return
    }
  }
  if (req.method === 'GET' && path === '/v1/shares') {
    send(res, 200, { items: [], next_cursor: null })
    return
  }
  if (req.method === 'GET' && !path.startsWith('/v1/') && (await serveStatic(path, res))) return
  sendProblem(res, problem(404, 'not_found', 'The resource does not exist'))
}

createServer((req, res) => {
  handle(req, res).catch(() => sendProblem(res, problem(500, 'internal', 'The mock failed')))
}).listen(port, '127.0.0.1', () => {
  process.stdout.write(`mock API on http://127.0.0.1:${port}\n`)
})

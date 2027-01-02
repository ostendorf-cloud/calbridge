// SPDX-License-Identifier: Elastic-2.0

import brand from '../shared/brand.json' with { type: 'json' }
import { createServer, STATUS_CODES, type IncomingMessage, type ServerResponse } from 'node:http'
import { readFile, stat } from 'node:fs/promises'
import { extname, join, normalize, resolve } from 'node:path'
import type { Schemas } from '@calbridge/api-client'
import {
  changingConnectionId,
  dataStates,
  failingConnectionId,
  makeAuditEntries,
  makeConnections,
  makeDataState,
  makeGrants,
  makeIdentities,
  makeOpenOffers,
  me,
} from './fixtures.ts'

// A small stand-in for the API, so the browser tests need no database and no provider. It answers the
// routes the browser tests use. It serves the fixtures with the types of the contract, so the app
// uses the generated client unchanged and moves to the real API by the address in /config.json.
// Never ships: it only runs in `task dev:mock` and in the browser tests.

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

const id = (n: number): string => `0197f2a0-0000-7000-8000-${String(n).padStart(12, '0')}`
const received = (): Schemas['Share'] => ({
  id: id(890),
  side: 'received',
  state: 'accepted',
  other_name: 'Alex',
  level: 'title',
  bound: true,
  source_gone: false,
  connected: false,
  ending: false,
  trouble: false,
  created_at: new Date().toISOString(),
  accepted_at: new Date().toISOString(),
  ended_at: null,
  expires_at: new Date().toISOString(),
})
// Each side hides its own entry only.
const hiddenShares = new Set<string>()
const hiddenKey = (share: string) => `${recipient ? 'recipient' : 'sharer'}:${share}`
let shares = [received()]
// The offers made here belong to one sharer. `POST /__mock/person` signs in the recipient, who sees
// only what the server shows that side. The token of an offer is in the mail alone, so a test reads
// it from `GET /__mock/offer`. The query `accepts` of `/__mock/person` names the account that accepts.
const defaultRecipient = 'Ben Beispiel'
let recipient = false
let recipientName = defaultRecipient
let offerTokens = new Map<string, string>()
let lastOffer: { token: string; to: string } | null = null

const recipientGrant = (): Schemas['Grant'] => ({
  ...makeGrants()[0]!,
  id: id(20),
  email: 'ben@example.org',
  calendars: [{ ...makeGrants()[0]!.calendars[0]!, id: id(151), name: 'Ben Home' }],
})
let recipientGrants = [recipientGrant()]

function visible(share: Schemas['Share']): Schemas['Share'] | null {
  if (!recipient) return share.side === 'offered' ? { ...share, connection_id: undefined } : share
  if (share.side !== 'offered' || share.accepted_at === null) return null
  return {
    ...share,
    side: 'received',
    other_name: 'Anna Muster',
    to_email: undefined,
    source_calendar_id: undefined,
  }
}

// The address rule of `invitation.NormalizeEmail` as far as the tests need it.
function validAddress(email: unknown): email is string {
  if (typeof email !== 'string') return false
  const text = email.trim()
  return text.length <= 254 && /^[^\s@<>,.]+(\.[^\s@<>,.]+)*@[^\s@<>,.]+(\.[^\s@<>,.]+)*$/.test(text)
}
let grants = makeGrants()
let connections = makeConnections()
let auditEntries = makeAuditEntries()
let identities = makeIdentities()
let deletionPending = false
let deletionUsed = false
let immediate = false
// An account that signs in by email link or through an organization, without a method to confirm with.
let methodFree = false
// The full sign-in of the session is older than ten minutes.
let staleSignIn = false
let signedIn = true
let otherSession = true
let nextPasskey = 700
let listReads = 0

function reset() {
  me.display_name = 'Anna Muster'
  hiddenShares.clear()
  shares = [received()]
  auditEntries = makeAuditEntries()
  grants = makeGrants()
  connections = makeConnections()
  identities = makeIdentities()
  signedIn = true
  otherSession = true
  listReads = 0
  recipient = false
  recipientName = defaultRecipient
  offerTokens = new Map()
  lastOffer = null
  recipientGrants = [recipientGrant()]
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

// The handler of accounts-go has problems of its own, without a title.
function sendAccountProblem(res: ServerResponse, status: number, code: string) {
  send(res, status, { status, code, detail: STATUS_CODES[status] }, true)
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
let nextGrant = 500
// The password the mock refuses, for an iCloud account and for the deletion of the own account.
const rejectedPassword = 'wrong-password'

function validationProblem(field: string): { status: number; body: Schemas['Problem'] } {
  const p = problem(400, 'validation_failed', 'The request is not valid')
  p.body.errors = [{ field, code: 'invalid_format' }]
  return p
}

function validCredentials(body: unknown): body is Schemas['ICloudCredentials'] {
  if (typeof body !== 'object' || body === null) return false
  const b = body as Record<string, unknown>
  if (typeof b.apple_id !== 'string' || b.apple_id === '' || b.apple_id.length > 254) return false
  if (typeof b.app_password !== 'string' || b.app_password === '' || b.app_password.length > 128) return false
  const s = b.poll_interval_seconds
  return s === undefined || (typeof s === 'number' && Number.isInteger(s) && s >= 300 && s <= 86400)
}

async function handle(req: IncomingMessage, res: ServerResponse) {
  const origin = req.headers.origin
  if (origin) {
    res.setHeader('Access-Control-Allow-Origin', origin)
    res.setHeader('Access-Control-Allow-Credentials', 'true')
    res.setHeader('Access-Control-Allow-Methods', 'GET, POST, PUT, PATCH, DELETE, OPTIONS')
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

  if (req.method === 'POST' && path === '/__mock/closed') {
    const date = new Date().toISOString()
    const ended: Schemas['Share'] = {
      ...received(),
      id: id(891),
      state: 'ended',
      other_name: 'Robin',
      ended_at: date,
      bound: false,
    }
    shares.push(
      ended,
      { ...ended, id: id(892), side: 'offered', to_email: 'lee@example.org' },
      {
        ...ended,
        id: id(893),
        side: 'offered',
        state: 'expired',
        to_email: 'pat@example.org',
        accepted_at: null,
        ended_at: null,
      },
      { ...ended, id: id(894), other_name: 'Sam', connected: true, ending: true, bound: true },
    )
    send(res, 200, { status: 'ok' })
    return
  }
  if (req.method === 'POST' && path === '/__mock/cleanup') {
    for (const s of shares)
      if (s.ending) {
        s.ending = false
        s.connected = false
        s.bound = false
      }
    connections = connections.filter((c) => !(c.share_id && c.state === 'ending'))
    send(res, 200, { status: 'ok' })
    return
  }
  if (req.method === 'GET' && path === '/__mock/offer') {
    send(res, 200, lastOffer)
    return
  }
  if (req.method === 'POST' && path === '/__mock/person') {
    recipient = url.searchParams.get('name') === 'recipient'
    recipientName = url.searchParams.get('accepts') ?? defaultRecipient
    me.display_name = recipient ? recipientName : 'Anna Muster'
    send(res, 200, { status: 'ok' })
    return
  }
  if (req.method === 'POST' && path === '/__mock/reset') {
    reset()
    signedIn = url.searchParams.get('mode') !== 'signed-out'
    deletionPending = false
    deletionUsed = false
    immediate = url.searchParams.get('mode') === 'immediate'
    staleSignIn = url.searchParams.get('mode') === 'stale'
    methodFree = staleSignIn || url.searchParams.get('mode') === 'method-free'
    if (url.searchParams.get('mode') === 'offers') shares = [...makeOpenOffers(), received()]
    const state = dataStates.find((name) => name === url.searchParams.get('mode'))
    if (state) ({ grants, connections, shares, auditEntries } = makeDataState(state))

    if (url.searchParams.get('mode') === 'gone') {
      const home = grants[0]?.calendars[0]
      const base = connections[0]
      if (!home || !base) throw new Error('Missing Home fixture')
      home.gone = true
      home.writable = false
      const share = {
        ...received(),
        source_gone: true,
        trouble: true,
        error_code: 'calendar_gone' as const,
        connected: true,
        connection_id: id(207),
      }
      shares = [
        share,
        {
          ...share,
          id: id(891),
          side: 'offered',
          source_calendar_id: home.id,
          to_email: 'sam@example.org',
          connection_id: undefined,
        },
        { ...received(), id: id(892), side: 'offered', bound: false, to_email: 'test@example.org' },
      ]
      connections.push({
        ...base,
        id: id(207),
        source_calendar_id: undefined,
        share_id: share.id,
        share_label: 'Alex · 00000890',
        trouble: true,
        rules: [],
      })
      for (const row of connections) {
        if (row.state === 'ending') continue
        if (row.share_id || row.source_calendar_id === home.id || row.target_calendar_id === home.id) {
          row.status = {
            ...row.status,
            next_run_at: null,
            error: {
              code: 'calendar_gone',
              calendar: row.target_calendar_id === home.id ? 'target' : 'source',
            },
          }
        }
      }
    }
    send(res, 200, { status: 'ok' })
    return
  }
  if (req.method === 'GET' && path === '/config.json' && staticDir !== null) {
    const origin = `http://${req.headers.host ?? `127.0.0.1:${port}`}`
    send(res, 200, {
      api_url: origin,
      imprint_url: 'https://example.com/imprint',
      privacy_url: 'https://example.com/privacy',
    })
    return
  }
  if (req.method === 'GET' && path === '/healthz') {
    send(res, 200, { status: 'ok' })
    return
  }
  const providers = [
    { id: 'oidc', kind: 'keycloak', display_name: 'Keycloak' },
    { id: 'google', kind: 'google', display_name: 'Google' },
    { id: 'microsoft', kind: 'microsoft', display_name: 'Microsoft' },
    { id: 'apple', kind: 'apple', display_name: 'Apple' },
  ]
  if (path === '/auth/v1/sign-in-methods') {
    res.setHeader('Set-Cookie', 'calbridge_csrf=fixture; Path=/; SameSite=Lax')
    send(res, 200, {
      providers,
      passkey: true,
      password: true,
      email_sign_in: true,
      signup: false,
      signup_mode: 'invitation_only',
      password_reset: true,
    })
    return
  }
  if (path === '/auth/v1/invitations/preview') {
    send(res, 200, { status: 'open', inviter: 'Demo', purpose: 'Calbridge' })
    return
  }
  if (path === '/auth/v1/oidc/results') {
    send(res, 403, { code: 'oidc_refused' })
    return
  }
  if (path === '/auth/v1/sessions' && req.method === 'GET') {
    const times = {
      created_at: '2026-12-01T10:00:00Z',
      last_used_at: '2026-12-10T10:00:00Z',
      expires_at: '2027-01-01T10:00:00Z',
    }
    send(res, 200, {
      items: (otherSession ? [true, false] : [true]).map((current) => ({ ...times, current })),
      next_cursor: '',
    })
    return
  }
  if (path === '/auth/v1/sessions/logout-others' || path === '/auth/v1/sessions/logout-all') {
    otherSession = false
    if (path.endsWith('logout-all')) signedIn = false
    res.writeHead(204).end()
    return
  }
  const person = { id: me.id, email: 'anna@example.org' }
  if (path === '/auth/v1/sessions/current' && req.method === 'GET') {
    if (signedIn) send(res, 200, person)
    else send(res, 401, { code: 'unauthorized' })
    return
  }
  if (path === '/auth/v1/accounts/current/profile') {
    if (req.method === 'PUT' || req.method === 'PATCH') {
      const body = (await readJson(req)) as { display_name: string }
      me.display_name = body.display_name
    }
    send(res, 200, {
      account_id: me.id,
      email: person.email,
      display_name: me.display_name,
      picture_version: null,
    })
    return
  }
  if (path === '/auth/v1/accounts/current/sign-in-methods') {
    send(res, 200, {
      password_set: !methodFree,
      totp_enabled: false,
      recovery_codes_remaining: 0,
      identities: {
        items: methodFree
          ? []
          : [
              {
                provider: providers[1],
                subject: 'fixture',
                email: person.email,
                linked_at: '2026-01-02T10:00:00Z',
                removable: true,
              },
            ],
        next_cursor: '',
      },
    })
    return
  }
  if (path === '/auth/v1/accounts/current/api-keys') {
    send(res, 200, { items: [], next_cursor: '' })
    return
  }
  if (path === '/auth/v1/accounts/current/deletion') {
    if (req.method === 'DELETE') {
      deletionPending = false
      deletionUsed = true
      send(res, 204, null)
    } else if (req.method === 'POST') {
      const proof = Object(await readJson(req)) as Record<string, unknown>
      const empty = Object.keys(proof).length === 0
      if (proof.current_password === rejectedPassword) {
        sendAccountProblem(res, 401, 'unauthorized')
        return
      }
      if (empty && (!methodFree || immediate)) {
        sendAccountProblem(res, 400, 'invalid')
        return
      }
      if (empty && staleSignIn) {
        sendAccountProblem(res, 403, 'fresh_authentication_required')
        return
      }
      deletionPending = !immediate
      deletionUsed = false
      if (immediate) signedIn = false
      send(res, 202, { status: immediate ? 'accepted' : 'confirmation_pending' })
    } else send(res, 200, { pending: deletionPending, email_confirmation_required: !immediate })
    return
  }
  if (path === '/auth/v1/account-deletions/preview' || path === '/auth/v1/account-deletions/confirm') {
    if (deletionUsed) send(res, 400, { code: 'invalid' })
    else if (path.endsWith('/preview'))
      send(res, 200, { email: 'demo@example.org', expires_at: new Date(Date.now() + 1800000).toISOString() })
    else {
      deletionUsed = true
      deletionPending = false
      send(res, 202, { status: 'accepted' })
    }
    return
  }
  if (req.method === 'GET' && path === '/v1/connect/providers') {
    const list: Schemas['ConnectProviderList'] = { items: ['google', 'microsoft'] }
    send(res, 200, list)
    return
  }
  if (req.method === 'GET' && path === '/v1/me') {
    if (!signedIn) sendProblem(res, problem(401, 'unauthenticated', 'A sign-in is required'))
    else send(res, 200, me)
    return
  }
  if (req.method === 'DELETE' && path === '/auth/v1/sessions/current') {
    signedIn = false
    res.writeHead(204)
    res.end()
    return
  }
  // The passkeys. The options are fixed and the answers are not verified: the browser tests only
  // check what the app does with them. The relying party is the host of the request.
  if (
    req.method === 'POST' &&
    (path === '/auth/v1/accounts/current/passkeys/registration/begin' ||
      path === '/auth/v1/sessions/passkeys/begin')
  ) {
    const rpId = (req.headers.host ?? 'localhost').replace(/:\d+$/, '')
    const challenge = 'bW9jay1jaGFsbGVuZ2UtMDEyMzQ1Njc4OWFiY2RlZg'
    if (path === '/auth/v1/sessions/passkeys/begin') {
      send(res, 200, { publicKey: { challenge, rpId, timeout: 60000, userVerification: 'required' } })
      return
    }
    send(res, 200, {
      publicKey: {
        rp: { id: rpId, name: brand.app.name },
        user: { id: 'AZf2oAAAcACAAAAAAAAAAQ', name: me.display_name, displayName: me.display_name },
        challenge,
        pubKeyCredParams: [{ type: 'public-key', alg: -7 }],
        timeout: 60000,
        authenticatorSelection: {
          residentKey: 'required',
          requireResidentKey: true,
          userVerification: 'required',
        },
        attestation: 'none',
      },
    })
    return
  }
  if (req.method === 'POST' && path === '/auth/v1/accounts/current/passkeys/registration/finish') {
    const body = await readJson(req)
    if (typeof body !== 'object' || body === null) {
      sendProblem(res, problem(400, 'passkey_invalid', 'The passkey could not be added'))
      return
    }
    const now = new Date().toISOString()
    const added = {
      id: `0197f2a0-0000-7000-8000-${String(nextPasskey++).padStart(12, '0')}`,
      provider: 'passkey',
      email: '',
      created_at: now,
      last_used_at: now,
    }
    identities = [...identities, added]
    send(res, 201, added)
    return
  }
  if (req.method === 'POST' && path === '/auth/v1/sessions/passkeys/finish') {
    await readJson(req)
    if (!identities.some((i) => i.provider === 'passkey')) {
      sendProblem(res, problem(401, 'signin_failed', 'The sign-in failed'))
      return
    }
    signedIn = true
    send(res, 200, person)
    return
  }
  const identityPath = /^\/auth\/v1\/accounts\/current\/passkeys\/([^/]+)$/.exec(path)
  if (req.method === 'DELETE' && identityPath) {
    if (identities.length <= 1) {
      sendProblem(res, problem(409, 'last_identity', 'The last identity of an account cannot be removed'))
      return
    }
    identities = identities.filter((i) => i.id !== identityPath[1])
    res.writeHead(204)
    res.end()
    return
  }
  if (req.method === 'GET' && path === '/v1/grants') {
    send(res, 200, { items: recipient ? recipientGrants : grants })
    return
  }
  if (req.method === 'POST' && path === '/v1/grants/icloud') {
    const body = await readJson(req)
    if (!validCredentials(body)) {
      sendProblem(res, validationProblem('apple_id'))
      return
    }
    if (body.app_password === rejectedPassword) {
      sendProblem(
        res,
        problem(422, 'icloud_credential_rejected', 'iCloud refuses the Apple ID or the password'),
      )
      return
    }
    // An Apple ID that is connected already gets the new password.
    const known = grants.find((g) => g.provider === 'icloud' && g.email === body.apple_id)
    if (known) {
      known.status = 'ok'
      known.status_reason = null
      if (body.poll_interval_seconds !== undefined) known.poll_interval_seconds = body.poll_interval_seconds
      send(res, 201, known)
      return
    }
    nextGrant += 1
    const grant: Schemas['Grant'] = {
      id: id(nextGrant),
      provider: 'icloud',
      email: body.apple_id,
      status: 'ok',
      status_reason: null,
      poll_interval_seconds: body.poll_interval_seconds ?? 900,
      created_at: new Date().toISOString(),
      calendars: [
        {
          id: id(nextGrant + 1000),
          name: 'Home',
          color: '#34c759',
          access_role: 'owner',
          tracked: true,
          gone: false,
          writable: true,
          last_error_code: null,
        },
      ],
    }
    grants.push(grant)
    send(res, 201, grant)
    return
  }
  const credential = /^\/v1\/grants\/icloud\/([^/]+)\/credential$/.exec(path)
  if (req.method === 'PUT' && credential) {
    const grant = grants.find((g) => g.id === credential[1] && g.provider === 'icloud')
    if (!grant) {
      sendProblem(res, problem(404, 'not_found', 'The resource does not exist'))
      return
    }
    const body = await readJson(req)
    if (!validCredentials(body)) {
      sendProblem(res, validationProblem('apple_id'))
      return
    }
    if (body.apple_id !== grant.email) {
      sendProblem(
        res,
        problem(409, 'icloud_account_mismatch', 'The credential belongs to another iCloud account'),
      )
      return
    }
    if (body.app_password === rejectedPassword) {
      sendProblem(
        res,
        problem(422, 'icloud_credential_rejected', 'iCloud refuses the Apple ID or the password'),
      )
      return
    }
    grant.status = 'ok'
    grant.status_reason = null
    send(res, 200, grant)
    return
  }
  const inUse = (calendar: string) =>
    connections.some((c) => c.source_calendar_id === calendar || c.target_calendar_id === calendar) ||
    shares.some(
      (s) =>
        s.source_calendar_id === calendar && (s.state === 'proposed' || s.state === 'accepted' || s.ending),
    )
  const tracking = /^\/v1\/grants\/([^/]+)\/calendars\/([^/]+)$/.exec(path)
  if (req.method === 'PATCH' && tracking) {
    const grant = grants.find((g) => g.id === tracking[1])
    const calendar = grant?.calendars.find((c) => c.id === tracking[2])
    const body = (await readJson(req)) as { tracked?: boolean } | undefined
    if (!grant || !calendar) sendProblem(res, problem(404, 'not_found', 'The resource does not exist'))
    else if (body?.tracked === false && inUse(calendar.id))
      sendProblem(res, problem(409, 'calendar_in_use', 'A connection uses this calendar'))
    else {
      calendar.tracked = body?.tracked === true
      send(res, 200, grant)
    }
    return
  }
  const grantMatch = /^\/v1\/grants\/([^/]+)$/.exec(path)
  if (grantMatch && (req.method === 'PATCH' || req.method === 'DELETE')) {
    const grant = grants.find((g) => g.id === grantMatch[1])
    if (!grant) {
      sendProblem(res, problem(404, 'not_found', 'The resource does not exist'))
      return
    }
    if (req.method === 'DELETE') {
      if (grant.calendars.some((c) => inUse(c.id))) {
        sendProblem(res, problem(409, 'grant_in_use', 'A connection uses a calendar of this account'))
        return
      }
      grants = grants.filter((g) => g !== grant)
      res.writeHead(204).end()
      return
    }
    const body = (await readJson(req)) as { poll_interval_seconds?: unknown } | undefined
    const seconds = body?.poll_interval_seconds
    if (
      seconds !== null &&
      (typeof seconds !== 'number' || !Number.isInteger(seconds) || seconds < 300 || seconds > 86400)
    ) {
      sendProblem(res, validationProblem('poll_interval_seconds'))
      return
    }
    grant.poll_interval_seconds = seconds
    send(res, 200, grant)
    return
  }
  if (req.method === 'POST' && path === '/v1/connections') {
    const input = (await readJson(req)) as Schemas['ConnectionCreate'] | undefined
    const shared =
      input && 'share_id' in input
        ? shares.find(
            (s) =>
              s.id === input.share_id &&
              s.state === 'accepted' &&
              !s.connected &&
              s.bound &&
              visible(s)?.side === 'received',
          )
        : undefined
    const body =
      input && 'share_id' in input
        ? shared
          ? {
              source_calendar_id: shared.id,
              target_calendar_id: input.target_calendar_id,
              level: shared.level,
              max_level: shared.level,
              rules: [],
            }
          : undefined
        : input
    if (!body || !validUpdate(body) || !body.source_calendar_id || !body.target_calendar_id) {
      sendProblem(res, problem(400, 'validation_failed', 'The request is not valid'))
      return
    }
    const known = connections.some(
      (c) =>
        c.source_calendar_id === body.source_calendar_id && c.target_calendar_id === body.target_calendar_id,
    )
    if (known) {
      sendProblem(res, problem(409, 'connection_exists', 'The connection exists already'))
      return
    }
    const created: Schemas['ConnectionDetail'] = {
      id: id((nextRule += 1)),
      source_calendar_id: body.source_calendar_id,
      target_calendar_id: body.target_calendar_id,
      level: body.level,
      max_level: body.max_level ?? body.level,
      state: 'active',
      keep_copies: false,
      status: {
        copies_synced: 0,
        copies_needs_attention: 0,
        last_run_at: null,
        last_synced_at: null,
        next_run_at: null,
        error: null,
      },
      updated_at: new Date().toISOString(),
      rules: (body.rules ?? []).map((rule, position) => ({
        id: id((nextRule += 1)),
        position,
        match: rule.match,
        action: rule.action,
      })),
    }
    if (shared) {
      delete created.source_calendar_id
      created.share_id = shared.id
      created.share_label = visible(shared)?.other_name ?? ''
      shared.connected = true
      shared.connection_id = created.id
    }
    connections.push(created)
    send(res, 201, created)
    return
  }
  const action = /^\/v1\/connections\/([^/]+)\/(pause|resume)$/.exec(path)
  if (req.method === 'POST' && action) {
    const connection = connections.find((c) => c.id === action[1])
    if (!connection) {
      sendProblem(res, problem(404, 'not_found', 'The resource does not exist'))
      return
    }
    if (connection.share_id || connection.state === 'ending') {
      sendProblem(res, problem(409, 'invalid_state', 'The action is not valid in the current state'))
      return
    }
    connection.state = action[2] === 'pause' ? 'paused' : 'active'
    connection.updated_at = new Date().toISOString()
    send(res, 200, connection)
    return
  }
  if (req.method === 'GET' && path === '/v1/connections') {
    listReads += 1
    // From the second read on, the changing connection reports copies that need attention.
    const mine = (connection: Schemas['ConnectionDetail']) => {
      const share = shares.find((s) => s.id === connection.share_id)
      return recipient ? share?.side === 'offered' : share?.side !== 'offered'
    }
    const items = connections.filter(mine).map((connection) => {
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
    if (req.method === 'DELETE') {
      const copies = url.searchParams.get('copies')
      if (copies !== 'remove' && (copies !== 'keep' || connection.share_id)) {
        sendProblem(res, problem(400, 'validation_failed', 'The request is not valid'))
        return
      }
      const h = shares.find((s) => s.id === connection.share_id)
      if (h) {
        h.state = 'ended'
        h.ended_at = new Date().toISOString()
        h.ending = true
      }
      // A repeated `remove` changes nothing, as at the server.
      if (connection.state === 'ending' && copies === 'remove') {
        res.writeHead(202)
        res.end()
        return
      }
      // Without copies to remove the connection is gone at once. Otherwise it is ending.
      if (copies === 'keep') connections = connections.filter((c) => c !== connection)
      else {
        connection.state = 'ending'
        connection.updated_at = new Date().toISOString()
      }
      res.writeHead(202)
      res.end()
      return
    }
    if (req.method === 'PATCH') {
      const body = await readJson(req)
      if (connection.share_id || !validUpdate(body)) {
        sendProblem(res, problem(400, 'validation_failed', 'The request is not valid'))
        return
      }
      if (connection.id === failingConnectionId) {
        sendProblem(res, problem(500, 'internal', 'The server failed to handle the request'))
        return
      }
      if (connection.share_id || connection.state === 'ending') {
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
  if (req.method === 'PUT' && path === '/__mock/audit-entries') {
    // A test sets the entries the list answers with, for example none.
    const body = await readJson(req)
    auditEntries = Array.isArray(body) ? (body as Schemas['AuditEntry'][]) : makeAuditEntries()
    send(res, 200, { status: 'ok' })
    return
  }
  if (req.method === 'GET' && path === '/v1/audit-entries') {
    const limit = Math.min(Math.max(Number(url.searchParams.get('limit') ?? 50) || 50, 1), 200)
    const offset = Number(url.searchParams.get('cursor') ?? 0) || 0
    const items = auditEntries.slice(offset, offset + limit)
    const next = offset + limit < auditEntries.length ? String(offset + limit) : null
    send(res, 200, { items, next_cursor: next })
    return
  }
  if (req.method === 'GET' && path === '/auth/v1/accounts/current/passkeys') {
    const passkeys = methodFree ? [] : identities.filter((i) => i.provider === 'passkey')
    send(res, 200, { items: passkeys, next_cursor: '' })
    return
  }
  if (req.method === 'POST' && path === '/v1/shares') {
    const input = (await readJson(req)) as Schemas['CreateShareRequest']
    if (!validAddress(input.email)) return sendProblem(res, validationProblem('email'))
    const offer: Schemas['Share'] = {
      ...received(),
      id: id(++nextRule),
      other_name: '',
      to_email: input.email.trim().toLowerCase(),
      side: 'offered',
      level: input.level,
      state: 'proposed',
      accepted_at: null,
      expires_at: new Date(Date.now() + 14 * 86_400_000).toISOString(),
      bound: !!input.source_calendar_id,
      source_calendar_id: input.source_calendar_id,
    }
    shares.unshift(offer)
    const token = String(nextRule).padStart(43, 'T')
    offerTokens.set(token, offer.id)
    lastOffer = { token, to: offer.to_email ?? '' }
    const created: Schemas['CreateShareResponse'] = { ...offer, email_sent: true }
    send(res, 201, created)
    return
  }
  if (req.method === 'POST' && path === '/v1/shares/accept') {
    if (!signedIn) return sendProblem(res, problem(401, 'unauthenticated', 'A sign-in is required'))
    const body = (await readJson(req)) as Partial<Schemas['AcceptShareRequest']> | undefined
    const offer = shares.find((s) => s.id === offerTokens.get(body?.token ?? ''))
    // An unknown, used, ended or expired token and an own offer answer alike, as at the server.
    if (!recipient || offer?.state !== 'proposed' || Date.parse(offer.expires_at) <= Date.now())
      return sendProblem(res, problem(400, 'share_token_invalid', 'The link of the share does not work'))
    offer.state = 'accepted'
    offer.accepted_at = new Date().toISOString()
    offer.other_name = recipientName
    send(res, 200, visible(offer))
    return
  }
  if (
    req.method === 'POST' &&
    (path === '/v1/shares/hide-ended' || /^\/v1\/shares\/[^/]+\/hide$/.test(path))
  ) {
    const single = path.endsWith('/hide')
    const entry = shares.find((s) => s.id === path.split('/')[3])
    const closed = (s: Schemas['Share']) => s.state === 'ended' || s.state === 'expired'
    if (!signedIn) return sendProblem(res, problem(401, 'unauthenticated', 'A sign-in is required'))
    if (single && !entry) return sendProblem(res, problem(404, 'not_found', 'The resource does not exist'))
    if (entry && (!closed(entry) || entry.ending)) {
      const conflict = problem(409, 'invalid_state', 'Invalid state')
      conflict.body.detail = entry.ending
        ? 'The copies are still being removed'
        : 'End the share or withdraw the offer first'
      return sendProblem(res, conflict)
    }
    for (const s of shares) {
      if ((!single || s === entry) && closed(s) && !s.ending) hiddenShares.add(hiddenKey(s.id))
    }
    res.writeHead(204)
    res.end()
    return
  }
  const share = shares.find((s) => path === '/v1/shares/' + s.id || path === '/v1/shares/' + s.id + '/end')
  if (share && req.method === 'PATCH' && share.side === 'offered' && !recipient) {
    const input = (await readJson(req)) as Schemas['UpdateShareRequest']
    if (input.source_calendar_id && !share.bound) {
      share.source_calendar_id = input.source_calendar_id
      share.bound = true
    }
    if (input.level) share.level = input.level
    send(res, 200, share)
    return
  }
  if (share && req.method === 'POST' && path.endsWith('/end')) {
    share.state = 'ended'
    share.ended_at ??= new Date().toISOString()
    share.ending = share.connected
    const linked = connections.find((c) => c.share_id === share.id)
    if (linked) linked.state = 'ending'
    res.writeHead(204)
    res.end()
    return
  }
  if (req.method === 'GET' && path === '/v1/shares') {
    const items = shares.filter((s) => !hiddenShares.has(hiddenKey(s.id))).map(visible)
    send(res, 200, { items: items.filter((s) => s !== null), next_cursor: null })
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

// SPDX-License-Identifier: Elastic-2.0

import { execFileSync } from 'node:child_process'
import { createHash, randomBytes } from 'node:crypto'

// What the tests ask of the running stack. The commands go through Compose, like the commands of
// an operator.

function composeArguments(): string[] {
  const compose = process.env.E2E_COMPOSE
  const project = process.env.E2E_PROJECT
  if (!compose || !project)
    throw new Error('E2E_COMPOSE and E2E_PROJECT are not set. Run task check:app-e2e.')
  const [command, ...rest] = compose.split(' ')
  return [command ?? '', ...rest, '--project-name', project, '--profile', 'app', '--profile', 'e2e']
}

function compose(args: string[], input?: string): string {
  const [command, ...rest] = composeArguments()
  return execFileSync(command ?? '', [...rest, ...args], { encoding: 'utf8', input })
}

/** Runs SQL as the owner of the tables and returns the rows without a header, columns split by `|`. */
function psql(sql: string): string {
  const options = ['-U', 'calbridge', '-d', 'calbridge', '-v', 'ON_ERROR_STOP=1', '-qtA']
  return compose(['exec', '-T', 'postgres', 'psql', ...options], sql).trim()
}

/** Adds an event of one hour, tomorrow, to a calendar of the Microsoft stub. */
export async function putStubEvent(email: string, calendar: string, subject: string): Promise<void> {
  const start = new Date(Date.now() + 24 * 60 * 60 * 1000)
  const response = await fetch(stubEventsUrl(email, calendar), {
    method: 'POST',
    body: JSON.stringify({
      subject,
      start: start.toISOString(),
      end: new Date(start.getTime() + 60 * 60 * 1000).toISOString(),
    }),
  })
  if (!response.ok) throw new Error(`the stub answered ${response.status}`)
}

/** The subjects of the events of a calendar of the Microsoft stub. */
export async function stubSubjects(email: string, calendar: string): Promise<string[]> {
  const response = await fetch(stubEventsUrl(email, calendar))
  if (!response.ok) throw new Error(`the stub answered ${response.status}`)
  const body = (await response.json()) as { value: { subject: string }[] }
  return body.value.map((event) => event.subject)
}

function stubEventsUrl(email: string, calendar: string): string {
  const stub = process.env.E2E_MICROSOFT_STUB_URL
  if (!stub) throw new Error('E2E_MICROSOFT_STUB_URL is not set. Run task check:app-e2e.')
  return `${stub}/stub/${encodeURIComponent(email)}/calendars/${calendar}/events`
}

/** Makes an invitation with the command of the API image. Returns the path and the fragment of its link. */
export function createInvitation(email: string): { path: string; hash: string } {
  const output = compose(['exec', '-T', 'api', '/calbridge-server', 'invite', 'create', '--email', email])
  const link = new URL(output.trim())
  return { path: link.pathname, hash: link.hash }
}

/**
 * Gives the open offer to an address a token the test knows. The mail with the real token goes
 * out by SMTP, which the stack has none of, and only the hash of a token is stored.
 */
export function setShareToken(email: string): string {
  const token = randomBytes(32).toString('base64url')
  const hash = createHash('sha256').update(Buffer.from(token, 'base64url')).digest('hex')
  const sql = `UPDATE shares SET token_hash = decode('${hash}', 'hex') WHERE to_email = '${email}' AND state = 'proposed';`
  psql(sql)
  return token
}

/** The stub uses the SHA-256 of the normalized email as its stable subject. */
export function authorizeProvider(email: string, account: string) {
  const issuer = process.env.OIDC_STUB_ISSUER
  if (issuer !== 'https://issuer.test:8443' || !/^[0-9a-f-]{36}$/.test(account))
    throw new Error('Invalid provider fixture')
  const subject = createHash('sha256').update(email.toLowerCase()).digest('hex')
  psql(
    `INSERT INTO accounts_go.oidc_identities (issuer,subject,account_id,created_at) VALUES ('${issuer}','${subject}','${account}',now());`,
  )
}

function accountId(account: string): string {
  if (!/^[0-9a-f-]{36}$/.test(account)) throw new Error('Invalid account ID')
  return account
}

/** Moves the full sign-in of every session of an account eleven minutes into the past. The sessions stay valid. */
export function ageSignIn(account: string) {
  const changed = psql(
    `WITH aged AS (UPDATE accounts_go.credential_authorizations SET created_at = now() - interval '11 minutes'
 WHERE account_id = '${accountId(account)}' AND stage = 'session' RETURNING id) SELECT count(*) FROM aged;`,
  )
  if (changed !== '1') throw new Error(`aged ${changed} sign-ins instead of 1`)
}

/** What the database holds of an account: the account itself and a deletion that waits or has started. */
export function accountRows(account: string): { account: boolean; deletion: boolean } {
  const id = accountId(account)
  const [exists, deletion] = psql(
    `SELECT EXISTS (SELECT FROM public.accounts WHERE id = '${id}') OR EXISTS (SELECT FROM accounts_go.accounts WHERE id = '${id}'),
 EXISTS (SELECT FROM accounts_go.account_mail_tokens WHERE account_id = '${id}' AND purpose = 'deletion')
 OR EXISTS (SELECT FROM accounts_go.account_deletions WHERE account_id = '${id}');`,
  ).split('|')
  return { account: exists === 't', deletion: deletion === 't' }
}

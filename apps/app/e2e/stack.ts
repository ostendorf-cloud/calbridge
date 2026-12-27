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
  return [command ?? '', ...rest, '--project-name', project, '--profile', 'app']
}

function compose(args: string[], input?: string): string {
  const [command, ...rest] = composeArguments()
  return execFileSync(command ?? '', [...rest, ...args], { encoding: 'utf8', input })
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
  compose(
    ['exec', '-T', 'postgres', 'psql', '-U', 'calbridge', '-d', 'calbridge', '-v', 'ON_ERROR_STOP=1'],
    sql,
  )
  return token
}

// SPDX-License-Identifier: Elastic-2.0

import { connectFailures, connectProviders, grantStatusReasons } from '@calbridge/api-client'
import type { Schemas } from '@calbridge/api-client'

const knownFailures: readonly string[] = connectFailures
const knownProviders: readonly string[] = connectProviders

const statusReasons: readonly string[] = grantStatusReasons

/** The message key of the `connect_error` the calendars page got from the callback. An unknown one gets the generic text. */
export function connectErrorKey(code: string | null | undefined): string {
  return code && knownFailures.includes(code) ? `grants.connectError.${code}` : 'grants.connectError.unknown'
}

const missingRead: Partial<Record<string, Schemas['ConnectProvider']>> = {
  google_calendar_read_required: 'google',
  microsoft_calendar_read_required: 'microsoft',
} satisfies Partial<Record<Schemas['ConnectError'], Schemas['ConnectProvider']>>

/**
 * The provider of a `connect_error` that says the person did not allow reading the calendars, or
 * `null` for every other code. The page keeps such a failure and links to the connect again.
 */
export function missingReadProvider(code: string): Schemas['ConnectProvider'] | null {
  return Object.hasOwn(missingRead, code) ? (missingRead[code] ?? null) : null
}

// The reasons that have their own text for a provider, because the way to fix them is another one.
const providerReasons: Record<string, readonly string[]> = {
  icloud: ['reauthorize', 'credential_unreadable'],
}

/**
 * The message key of the reason a grant needs attention. A provider with its own text for the
 * reason gets it, the others and an unknown or missing reason get the generic text.
 */
export function statusReasonKey(reason: string | null | undefined, provider?: string): string {
  if (!reason || !statusReasons.includes(reason)) return 'grants.reason.unknown'
  if (provider && Object.hasOwn(providerReasons, provider) && providerReasons[provider]?.includes(reason)) {
    return `grants.reason.${provider}.${reason}`
  }
  return `grants.reason.${reason}`
}

/** Whether the person replaces the password of the grant: an iCloud account that needs attention. */
export function canReplacePassword(grant: Pick<Schemas['Grant'], 'provider' | 'status'>): boolean {
  return grant.provider === 'icloud' && grant.status === 'needs_attention'
}

/**
 * Whether the person can start the connect from the grant again: the grant needs attention and the
 * server has a client for its provider. `providers` is the list of `GET /v1/connect/providers`.
 */
export function canConnectAgain(
  grant: Pick<Schemas['Grant'], 'provider' | 'status'>,
  providers: readonly string[],
): boolean {
  return (
    grant.status === 'needs_attention' &&
    knownProviders.includes(grant.provider) &&
    providers.includes(grant.provider)
  )
}

/** The address that starts the connect. The browser opens it, because the answer is a redirect. */
export function connectStartUrl(apiUrl: string, provider: string): string {
  let end = apiUrl.length
  while (end > 0 && apiUrl[end - 1] === '/') end -= 1
  return `${apiUrl.slice(0, end)}/v1/connect/${encodeURIComponent(provider)}/start`
}

export type ConnectResult = { kind: 'connected'; provider: string } | { kind: 'failed'; code: string }

function first(value: unknown): string | null {
  const one = Array.isArray(value) ? value[0] : value
  return typeof one === 'string' && one !== '' ? one : null
}

/**
 * What the callback of the API put in the query of the calendars page: `connected=<provider>` or
 * `connect_error=<code>`. A failure wins when both are there. A provider the app does not know is no result.
 */
export function connectResult(query: Record<string, unknown>): ConnectResult | null {
  const error = first(query.connect_error)
  if (error !== null) return { kind: 'failed', code: error }
  const provider = first(query.connected)
  if (provider !== null && knownProviders.includes(provider)) return { kind: 'connected', provider }
  return null
}

/** A color of a calendar the provider gave, or `null` when it is no hex color. It is data, not a token. */
export function calendarColor(value: string): string | null {
  return /^#[0-9a-f]{6}$/i.test(value) ? value : null
}

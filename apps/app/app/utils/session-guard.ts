// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@calbridge/api-client'

export type Account = Schemas['Me']

/** The pages a person sees without a session. A path is `/{locale}` plus one of these. */
export const publicPaths = ['/sign-in', '/invite', '/shares/accept'] as const

/** The pages that exist without a locale. The app takes them to the same page under a locale. */
export const unprefixedPaths = [
  '/',
  '/sign-in',
  '/invite',
  '/shares/accept',
  '/settings/identities',
  '/calendars',
] as const

export interface GuardDeps {
  /** The active locale code, for example `en-US`. */
  locale: string
  /** Returns the signed-in account, or `null` without a session. Throws for other errors. */
  loadSession: () => Promise<Account | null>
}

/** `null` lets the navigation pass. */
export type GuardResult = null | { redirect: string } | { unavailable: true }

export function signInPath(locale: string): string {
  return `/${locale}/sign-in`
}

/** Whether the path (without its locale) needs no session. */
export function isPublicPath(path: string, locale: string): boolean {
  const lower = path.toLowerCase().replace(/\/+$/, '')
  return publicPaths.some((p) => lower === `/${locale}${p}`.toLowerCase())
}

/**
 * Decides where a navigation goes. Without a session every page except the public ones goes to
 * the sign-in page. A person with a session who opens the sign-in page goes on to the calendars.
 * When the session call fails for another reason than a missing session, the answer is
 * `unavailable`.
 */
export async function guardSession(to: { path: string }, deps: GuardDeps): Promise<GuardResult> {
  let account: Account | null
  try {
    account = await deps.loadSession()
  } catch {
    return { unavailable: true }
  }
  if (to.path.toLowerCase().replace(/\/+$/, '') === signInPath(deps.locale).toLowerCase()) {
    return account ? { redirect: `/${deps.locale}/calendars` } : null
  }
  if (account || isPublicPath(to.path, deps.locale)) return null
  return { redirect: signInPath(deps.locale) }
}

/**
 * The address of an unprefixed page under a locale, or `null` when the path is no such page.
 * The query (the sign-in sends `?error=`) and the fragment (it holds a token) stay.
 */
export function prefixedAddress(path: string, hash: string, locale: string, search = ''): string | null {
  const clean = path.replace(/\/+$/, '') || '/'
  if (!(unprefixedPaths as readonly string[]).includes(clean)) return null
  // The API ends a link of an identity here. The identities are a part of the settings page.
  const page = clean === '/settings/identities' ? '/settings' : clean === '/' ? '' : clean
  return `/${locale}${page}${search}${hash}`
}

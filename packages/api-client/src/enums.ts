// SPDX-License-Identifier: Elastic-2.0

import type { components } from './schema'

// The value lists of the contract, one source for the whole app. Each list is built from a
// `Record<Enum, true>`, so a new value in the contract fails the type check until it is added here.

type Schemas = components['schemas']

function listOf<T extends string>(record: Record<T, true>): T[] {
  return Object.keys(record) as T[]
}

export const errorCodes = listOf<Schemas['ErrorCode']>({
  unauthenticated: true,
  origin_not_allowed: true,
  forbidden: true,
  not_found: true,
  validation_failed: true,
  conflict: true,
  invalid_state: true,
  last_identity: true,
  identity_in_use: true,
  signin_failed: true,
  passkey_invalid: true,
  payload_too_large: true,
  rate_limited: true,
  icloud_credential_rejected: true,
  icloud_account_mismatch: true,
  provider_unavailable: true,
  grant_in_use: true,
  calendar_gone: true,
  calendar_in_use: true,
  share_token_invalid: true,
  share_limit_reached: true,
  connection_exists: true,
  connection_limit_reached: true,
  target_not_writable: true,
  not_implemented: true,
  internal: true,
})

export const connectionLevels = listOf<Schemas['ConnectionLevel']>({
  busy: true,
  title: true,
  details: true,
})

export const connectionRuleActions = listOf<Schemas['ConnectionRuleAction']>({
  skip: true,
  busy: true,
  title: true,
  details: true,
})

export const connectionErrorCodes = listOf<Schemas['ConnectionErrorCode']>({
  reauthorize: true,
  forbidden: true,
  not_found: true,
  calendar_gone: true,
  target_not_owned: true,
  write_not_granted: true,
  rate_limited: true,
  unavailable: true,
  invalid_response: true,
  unfinished: true,
  internal: true,
})

export const fieldErrorCodes = listOf<Schemas['FieldErrorCode']>({
  required: true,
  invalid_format: true,
  too_long: true,
  too_short: true,
  out_of_range: true,
  not_unique: true,
})

export const shareLevels = listOf<Schemas['ShareLevel']>({ busy: true, title: true, details: true })

export const shareStates = listOf<Schemas['ShareState']>({
  proposed: true,
  accepted: true,
  ended: true,
  expired: true,
})

export const shareLimits = listOf<Schemas['ShareLimit']>({
  open_offers: true,
  accepted: true,
  offers_per_day: true,
})

export const apiLocales = listOf<Schemas['Locale']>({ en: true, de: true })

export const identityKinds = listOf<Schemas['IdentityKind']>({
  oidc: true,
  google: true,
  microsoft: true,
  apple: true,
  passkey: true,
})

export const identityProviders = listOf<Schemas['IdentityProvider']>({
  oidc: true,
  google: true,
  microsoft: true,
  apple: true,
})

/** The failure codes the callback puts in `?error=` of the sign-in page. They are not API error codes. */
export const signInFailures = listOf<Schemas['SigninError']>({
  invitation_invalid: true,
  invitation_email_mismatch: true,
  email_in_use: true,
  not_registered: true,
  signin_failed: true,
})

/** The codes of a failed link, in `?error=` of the address `/settings/identities` that the API sends. */
export const linkFailures = listOf<Schemas['LinkError']>({
  identity_in_use: true,
  signin_failed: true,
})

/** The providers a calendar account can be connected at, in the browser. */
export const connectProviders = listOf<Schemas['ConnectProvider']>({ google: true, microsoft: true })

/** The codes of a failed connect, in `?connect_error=` of the calendars page that the API sends. */
export const connectFailures = listOf<Schemas['ConnectError']>({
  connect_failed: true,
  provider_unavailable: true,
  google_calendar_read_required: true,
  microsoft_calendar_read_required: true,
})

/** The providers a grant can have. iCloud is connected through its own route. */
export const grantProviders = listOf<Schemas['Grant']['provider']>({
  google: true,
  microsoft: true,
  icloud: true,
})

export const grantStatuses = listOf<Schemas['Grant']['status']>({ ok: true, needs_attention: true })

/**
 * The reasons of a grant that needs attention which the app has a text for. The contract says a
 * code and does not close the list, so any other reason gets the generic text.
 */
export const grantStatusReasons: string[] = ['reauthorize', 'credential_unreadable']

export const grantCalendarRoles = listOf<Schemas['GrantCalendar']['access_role']>({
  owner: true,
  writer: true,
  reader: true,
})

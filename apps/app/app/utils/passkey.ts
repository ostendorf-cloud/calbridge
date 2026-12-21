// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@calbridge/api-client'

/** The result of a call to the authenticator. A person who cancels is no error. */
export type PasskeyResult =
  { status: 'done'; credential: Schemas['PasskeyCredential'] } | { status: 'cancelled' }

/** The provider of the identities that are passkeys. */
export const passkeyProvider = 'passkey'

/** Whether the browser reads the JSON options of WebAuthn and writes the JSON of a credential. */
export function passkeySupported(): boolean {
  if (typeof window === 'undefined' || typeof window.PublicKeyCredential === 'undefined') return false
  const api = window.PublicKeyCredential
  return (
    typeof api.parseCreationOptionsFromJSON === 'function' &&
    typeof api.parseRequestOptionsFromJSON === 'function'
  )
}

/** The browser answers a cancel, a timeout or a refusal of the person with these errors. */
function cancelled(error: unknown): boolean {
  return error instanceof DOMException && (error.name === 'NotAllowedError' || error.name === 'AbortError')
}

async function ask(call: () => Promise<Credential | null>): Promise<PasskeyResult> {
  try {
    const credential = await call()
    if (credential === null) return { status: 'cancelled' }
    return {
      status: 'done',
      credential: (credential as PublicKeyCredential).toJSON() as Schemas['PasskeyCredential'],
    }
  } catch (error) {
    if (cancelled(error)) return { status: 'cancelled' }
    throw error
  }
}

/** Asks the authenticator to make a passkey for the options of the API. */
export function createPasskey(options: Schemas['PasskeyOptions']): Promise<PasskeyResult> {
  return ask(() =>
    navigator.credentials.create({
      publicKey: PublicKeyCredential.parseCreationOptionsFromJSON(
        options.publicKey as unknown as PublicKeyCredentialCreationOptionsJSON,
      ),
    }),
  )
}

/** Asks the authenticator to sign the challenge of the API with one of its passkeys. */
export function getPasskey(options: Schemas['PasskeyOptions']): Promise<PasskeyResult> {
  return ask(() =>
    navigator.credentials.get({
      publicKey: PublicKeyCredential.parseRequestOptionsFromJSON(
        options.publicKey as unknown as PublicKeyCredentialRequestOptionsJSON,
      ),
    }),
  )
}

/** How many of the identities are passkeys. */
export function countPasskeys(identities: readonly Pick<Schemas['Identity'], 'provider'>[]): number {
  return identities.filter((i) => i.provider === passkeyProvider).length
}

/** The hint to add another passkey shows while the account has fewer than two. */
export function needsSecondPasskey(identities: readonly Pick<Schemas['Identity'], 'provider'>[]): boolean {
  return countPasskeys(identities) < 2
}

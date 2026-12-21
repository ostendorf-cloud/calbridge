// SPDX-License-Identifier: Elastic-2.0

import { useQueryCache } from '@pinia/colada'

/** The body of a successful answer. The client throws for every failure. */
function body<T>(result: { data?: T }): T {
  if (result.data === undefined) throw new Error('The API answered without a body')
  return result.data
}

/** Adding a passkey while signed in, signing in with one, and removing one. */
export function usePasskeys() {
  const { $api } = useNuxtApp()
  const cache = useQueryCache()
  const session = useSessionStore()

  /** Makes a passkey on the device of the person. Resolves to `cancelled` when the person cancels. */
  async function add(): Promise<'added' | 'cancelled'> {
    const options = body(await $api.POST('/v1/me/passkeys/registration'))
    const made = await createPasskey(options)
    if (made.status === 'cancelled') return 'cancelled'
    try {
      await $api.POST('/v1/me/passkeys/registration/finish', { body: made.credential })
    } finally {
      void cache.invalidateQueries({ key: ['identities'] })
      void cache.invalidateQueries({ key: ['audit-entries'] })
    }
    return 'added'
  }

  /** Signs in with a passkey. The session cookie is set by the API. */
  async function signIn(): Promise<'signed-in' | 'cancelled'> {
    const options = body(await $api.POST('/v1/auth/passkey/start'))
    const got = await getPasskey(options)
    if (got.status === 'cancelled') return 'cancelled'
    await $api.POST('/v1/auth/passkey/finish', { body: got.credential })
    try {
      sessionStorage.setItem(signedInMarker, '1')
    } catch {
      // Without storage the app keeps the language of the page.
    }
    session.clear()
    return 'signed-in'
  }

  /** Removes an identity of the account. The API refuses the last one. */
  async function remove(identityId: string): Promise<void> {
    try {
      await $api.DELETE('/v1/me/identities/{identity_id}', { params: { path: { identity_id: identityId } } })
    } finally {
      void cache.invalidateQueries({ key: ['identities'] })
      void cache.invalidateQueries({ key: ['audit-entries'] })
    }
  }

  return { add, signIn, remove }
}

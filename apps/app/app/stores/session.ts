// SPDX-License-Identifier: Elastic-2.0

import { accountClient } from '#ui/accounts'
import { defineStore } from 'pinia'
import { ref } from 'vue'
import { ApiError } from '@calbridge/api-client'

/** Set before the browser leaves for the sign-in, so the app takes the language of the account afterwards. */
export const signedInMarker = 'calbridge_signed_in'

// Client state of the session. Filled from GET /v1/me.
export const useSessionStore = defineStore('session', () => {
  const user = ref<Account | null>(null)
  const loaded = ref(false)
  let pending: Promise<Account | null> | null = null

  async function fetchUser(): Promise<Account | null> {
    const { $api } = useNuxtApp()
    try {
      const { data } = await $api.GET('/v1/me')
      user.value = data ?? null
    } catch (error) {
      if (error instanceof ApiError && error.code === 'unauthenticated') {
        user.value = null
      } else {
        throw error
      }
    }
    loaded.value = true
    return user.value
  }

  /** Returns the account. Asks the API once, then answers from memory. */
  function load(): Promise<Account | null> {
    if (loaded.value) return Promise.resolve(user.value)
    pending ??= fetchUser().finally(() => {
      pending = null
    })
    return pending
  }

  /** Forgets the session. The next navigation asks the API again. */
  function clear() {
    user.value = null
    loaded.value = false
  }

  /** Ends the session on the server, then forgets it. Throws when the server does not answer. */
  async function signOut() {
    await accountClient(accountConfig()).DELETE('/v1/sessions/current', {
      params: { header: { Origin: location.origin } },
    })
    clear()
  }

  return { user, loaded, load, clear, signOut }
})

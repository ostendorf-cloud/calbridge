// SPDX-License-Identifier: Elastic-2.0

import { useMutation, useQueryCache } from '@pinia/colada'
import { ApiError, type Schemas } from '@calbridge/api-client'

/** The body of a successful answer. The client throws for every failure. */
function body<T>(result: { data?: T }): T {
  if (result.data === undefined) throw new Error('The API answered without a body')
  return result.data
}

/** The changes of shares, of the connected calendar accounts and of the account. Each one refreshes the lists it touches. */
export function useMutations() {
  const { $api } = useNuxtApp()
  const cache = useQueryCache()
  const session = useSessionStore()

  const offerShare = useMutation({
    mutation: async (input: Schemas['CreateShareRequest']) =>
      body(await $api.POST('/v1/shares', { body: input })),
    onSettled: () => {
      void cache.invalidateQueries({ key: ['shares'] })
      void cache.invalidateQueries({ key: ['audit-entries'] })
      void cache.invalidateQueries({ key: [connectionsKey] })
    },
  })

  const changeLevel = useMutation({
    mutation: async (input: { id: string } & Schemas['UpdateShareRequest']) =>
      body(
        await $api.PATCH('/v1/shares/{id}', {
          params: { path: { id: input.id } },
          body: { level: input.level, source_calendar_id: input.source_calendar_id },
        }),
      ),
    onSettled: () => {
      void cache.invalidateQueries({ key: ['shares'] })
      void cache.invalidateQueries({ key: ['audit-entries'] })
      void cache.invalidateQueries({ key: [connectionsKey] })
    },
  })

  const hideShare = useMutation({
    mutation: async (id: string) => {
      try {
        await $api.POST('/v1/shares/{id}/hide', { params: { path: { id } } })
      } catch (error) {
        if (!(error instanceof ApiError && error.code === 'not_found')) throw error
      }
    },
    onSettled: () => cache.invalidateQueries({ key: ['shares'] }),
  })
  const hideEndedShares = useMutation({
    mutation: async () => {
      await $api.POST('/v1/shares/hide-ended')
    },
    onSettled: () => cache.invalidateQueries({ key: ['shares'] }),
  })

  const endShare = useMutation({
    mutation: async (id: string) => {
      await $api.POST('/v1/shares/{id}/end', { params: { path: { id } } })
    },
    onSettled: () => {
      void cache.invalidateQueries({ key: ['audit-entries'] })
      void cache.invalidateQueries({ key: [connectionsKey] })
      return cache.invalidateQueries({ key: ['shares'] })
    },
  })

  const acceptShare = useMutation({
    mutation: async (token: string) => body(await $api.POST('/v1/shares/accept', { body: { token } })),
    onSettled: () => {
      void cache.invalidateQueries({ key: ['shares'] })
      void cache.invalidateQueries({ key: ['audit-entries'] })
      void cache.invalidateQueries({ key: [connectionsKey] })
    },
  })

  const setTracked = useMutation({
    mutation: async (input: { grant: string; calendar: string; tracked: boolean }) =>
      body(
        await $api.PATCH('/v1/grants/{grant_id}/calendars/{calendar_id}', {
          params: { path: { grant_id: input.grant, calendar_id: input.calendar } },
          body: { tracked: input.tracked },
        }),
      ),
    onSettled: () => void cache.invalidateQueries({ key: ['grants'] }),
  })

  const removeGrant = useMutation({
    mutation: async (id: string) => {
      await $api.DELETE('/v1/grants/{grant_id}', { params: { path: { grant_id: id } } })
    },
    onSettled: () => void cache.invalidateQueries({ key: ['grants'] }),
  })

  // The two requests with a password are no `useMutation`: Pinia Colada keeps the variables of a
  // mutation in its store until the page is left, and the password must not be there. They are plain
  // functions, and the password is only an argument of the request.
  const connecting = ref(false)
  const replacing = ref(false)

  async function connectICloud(input: Schemas['ICloudCredentials']) {
    connecting.value = true
    try {
      return body(await $api.POST('/v1/grants/icloud', { body: input }))
    } finally {
      connecting.value = false
      void cache.invalidateQueries({ key: ['grants'] })
    }
  }

  async function replaceICloudCredential(grant: string, credentials: Schemas['ICloudCredentials']) {
    replacing.value = true
    try {
      return body(
        await $api.PUT('/v1/grants/icloud/{grant_id}/credential', {
          params: { path: { grant_id: grant } },
          body: credentials,
        }),
      )
    } finally {
      replacing.value = false
      void cache.invalidateQueries({ key: ['grants'] })
    }
  }

  const iCloudBusy = computed(() => connecting.value || replacing.value)

  const updateGrant = useMutation({
    mutation: async (input: { grant: string; poll_interval_seconds: number }) =>
      body(
        await $api.PATCH('/v1/grants/{grant_id}', {
          params: { path: { grant_id: input.grant } },
          body: { poll_interval_seconds: input.poll_interval_seconds },
        }),
      ),
    onSettled: () => void cache.invalidateQueries({ key: ['grants'] }),
  })

  const updateAccount = useMutation({
    mutation: async (changes: Schemas['UpdateMeRequest']) =>
      body(await $api.PATCH('/v1/me', { body: changes })),
    onSuccess: (account) => {
      session.user = account
    },
  })

  // The answer holds the connection with its rules. It replaces the cache of the connection at
  // once, and the list and the graph read again.
  const updateConnection = useMutation({
    mutation: async (input: { id: string; changes: Schemas['ConnectionUpdate'] }) =>
      body(
        await $api.PATCH('/v1/connections/{connection_id}', {
          params: { path: { connection_id: input.id } },
          body: input.changes,
        }),
      ),
    onSuccess: (connection) => {
      cache.setQueryData([connectionsKey, 'connection', connection.id], connection)
    },
    onSettled: () => void cache.invalidateQueries({ key: [connectionsKey, 'connections'] }),
  })

  const refreshConnections = () => {
    void cache.invalidateQueries({ key: [connectionsKey] })
    void cache.invalidateQueries({ key: ['shares'] })
    void cache.invalidateQueries({ key: ['audit-entries'] })
  }

  // The create can switch the reading of the source on, so the calendars are read again too.
  const createConnection = useMutation({
    mutation: async (input: Schemas['ConnectionCreate']) =>
      body(await $api.POST('/v1/connections', { body: input })),
    onSettled: () => {
      refreshConnections()
      void cache.invalidateQueries({ key: ['grants'] })
    },
  })

  const pauseConnection = useMutation({
    mutation: async (id: string) =>
      body(
        await $api.POST('/v1/connections/{connection_id}/pause', { params: { path: { connection_id: id } } }),
      ),
    onSettled: refreshConnections,
  })

  const resumeConnection = useMutation({
    mutation: async (id: string) =>
      body(
        await $api.POST('/v1/connections/{connection_id}/resume', {
          params: { path: { connection_id: id } },
        }),
      ),
    onSettled: refreshConnections,
  })

  const deleteConnection = useMutation({
    mutation: async (input: { id: string; copies: 'remove' | 'keep' }) => {
      await $api.DELETE('/v1/connections/{connection_id}', {
        params: { path: { connection_id: input.id }, query: { copies: input.copies } },
      })
    },
    onSettled: refreshConnections,
  })

  return {
    createConnection,
    pauseConnection,
    resumeConnection,
    deleteConnection,
    offerShare,
    changeLevel,
    endShare,
    hideShare,
    hideEndedShares,
    acceptShare,
    updateAccount,
    setTracked,
    removeGrant,
    connectICloud,
    replaceICloudCredential,
    iCloudBusy,
    updateGrant,
    updateConnection,
  }
}

/**
 * Leaves for the sign-in at the API, which sends the browser to the provider and back. The API
 * ends the sign-in at the app, on `/` or on `/sign-in?error=`. A token of an invitation goes along
 * as a query of this one request, and the API keeps it on the server.
 */
export function useProviderSignIn() {
  const { $settings } = useNuxtApp()
  return (provider: Schemas['IdentityProvider'], options: { invitationToken?: string } = {}) => {
    try {
      sessionStorage.setItem(signedInMarker, '1')
    } catch {
      // Without storage the app keeps the language of the page.
    }
    window.location.assign(signInStartUrl($settings.api_url, provider, options.invitationToken))
    return Promise.resolve()
  }
}

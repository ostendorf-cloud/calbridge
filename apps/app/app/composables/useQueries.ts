// SPDX-License-Identifier: Elastic-2.0

import { useInfiniteQuery, useQuery } from '@pinia/colada'
import type { EntryKey } from '@pinia/colada'
import { identityProviders, type Schemas } from '@calbridge/api-client'

interface Page<T> {
  items: T[]
  next_cursor: string | null
}

// Every server read of the app. The first part of each key is a root that the mutations invalidate.

/** The body of a successful answer. The client throws for every failure. */
function body<T>(result: { data?: T }): T {
  if (result.data === undefined) throw new Error('The API answered without a body')
  return result.data
}

function useCursorList<T, P extends Page<T>>(
  key: () => EntryKey,
  fetchPage: (cursor: string | null, signal: AbortSignal) => Promise<P>,
) {
  const query = useInfiniteQuery({
    key,
    query: ({ pageParam, signal }) => fetchPage(pageParam, signal),
    initialPageParam: null as string | null,
    getNextPageParam: (last) => last.next_cursor,
  })
  const items = computed(() => query.data.value?.pages.flatMap((page) => page.items) ?? [])
  return { query, items }
}

/** The shares of the account, newest first, a page at a time. */
export function useSharesQuery() {
  const { $api } = useNuxtApp()
  const list = useCursorList<Schemas['Share'], Schemas['SharePage']>(
    () => ['shares'],
    async (cursor, signal) =>
      body(
        await $api.GET('/v1/shares', {
          params: { query: { limit: 50, ...(cursor ? { cursor } : {}) } },
          signal,
        }),
      ),
  )
  return list
}

/** The audit entries of the account, newest first, a page at a time. */
export function useAuditEntriesQuery() {
  const { $api } = useNuxtApp()
  return useCursorList<Schemas['AuditEntry'], Schemas['AuditEntryPage']>(
    () => ['audit-entries'],
    async (cursor, signal) =>
      body(
        await $api.GET('/v1/audit-entries', {
          params: { query: { limit: 50, ...(cursor ? { cursor } : {}) } },
          signal,
        }),
      ),
  )
}

/** The sign-in methods of the account. */
export function useIdentitiesQuery() {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['identities'],
    query: async ({ signal }) => body(await $api.GET('/v1/me/identities', { signal })),
  })
}

/** The connected calendar accounts of the person with their calendars. */
export function useGrantsQuery() {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['grants'],
    query: async ({ signal }) => body(await $api.GET('/v1/grants', { signal })).items,
  })
}

/** The providers the server has a sign-in for. A name the app does not know is left out. */
export function useSignInProvidersQuery() {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['sign-in-providers'],
    query: async ({ signal }) => {
      const list = body(await $api.GET('/v1/auth/providers', { signal }))
      return {
        items: list.items.filter((provider) => identityProviders.includes(provider)),
        name: list.oidc_button_name?.trim(),
      }
    },
  })
}

/** The providers the server can connect a calendar account at. */
export function useConnectProvidersQuery() {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['connect-providers'],
    query: async ({ signal }) => body(await $api.GET('/v1/connect/providers', { signal })).items,
  })
}

/** The root of the keys of the connections view. A change of a connection invalidates it. */
export const connectionsKey = 'connections-graph'

const connectionPageSize = 200
const connectionPageLimit = 20

/**
 * Every connection of the organization. The graph needs all of them, so the query follows the
 * cursor until the end, and stops at a bound so that a broken cursor cannot loop.
 */
export function useConnectionsQuery() {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => [connectionsKey, 'connections'],
    query: async ({ signal }) => {
      const items: Schemas['Connection'][] = []
      let cursor: string | null = null
      for (let page = 0; page < connectionPageLimit; page += 1) {
        const result: Schemas['ConnectionPage'] = body(
          await $api.GET('/v1/connections', {
            params: { query: { limit: connectionPageSize, ...(cursor ? { cursor } : {}) } },
            signal,
          }),
        )
        items.push(...result.items)
        cursor = result.next_cursor
        if (cursor === null) break
      }
      return items
    },
    refetchOnWindowFocus: 'always',
  })
}

/** One connection with its rules. Waits for an ID. */
export function useConnectionQuery(id: MaybeRefOrGetter<string | null>) {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => [connectionsKey, 'connection', toValue(id) ?? ''],
    enabled: () => toValue(id) !== null,
    query: async ({ signal }) => {
      const connectionId = toValue(id)
      if (connectionId === null) throw new Error('No connection is selected')
      return body(
        await $api.GET('/v1/connections/{connection_id}', {
          params: { path: { connection_id: connectionId } },
          signal,
        }),
      )
    },
  })
}

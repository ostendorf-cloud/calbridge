// SPDX-License-Identifier: Elastic-2.0

import { useInfiniteQuery, useQuery } from '@pinia/colada'
import type { EntryKey } from '@pinia/colada'
import type { Schemas } from '@calbridge/api-client'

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

/** The providers the server can connect a calendar account at. */
export function useConnectProvidersQuery() {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['connect-providers'],
    query: async ({ signal }) => body(await $api.GET('/v1/connect/providers', { signal })).items,
  })
}

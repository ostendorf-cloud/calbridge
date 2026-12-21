// SPDX-License-Identifier: Elastic-2.0

export type ViewStatus = 'loading' | 'error' | 'empty' | 'content'

/**
 * Picks one of the four states of a view. A failed refresh or a failed "Load
 * more" keeps the list: the view stays content and the frame shows the error.
 */
export function pickViewStatus(status: 'pending' | 'error' | 'success', count: number): ViewStatus {
  if (status === 'pending') return 'loading'
  if (count > 0) return 'content'
  return status === 'error' ? 'error' : 'empty'
}

export function useViewState(
  query: { status: Ref<'pending' | 'error' | 'success'> },
  count: MaybeRefOrGetter<number>,
) {
  return computed(() => pickViewStatus(query.status.value, toValue(count)))
}

/** A string query parameter that lives in the URL. `null` removes it. */
export function useQueryParam(name: string) {
  const route = useRoute()
  const router = useRouter()
  return computed<string | null>({
    get() {
      const value = route.query[name]
      const first = Array.isArray(value) ? value[0] : value
      return typeof first === 'string' && first !== '' ? first : null
    },
    set(value) {
      const query = { ...route.query, [name]: value === null || value === '' ? undefined : value }
      void router.replace({ query })
    },
  })
}

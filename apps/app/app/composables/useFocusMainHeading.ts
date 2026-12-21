// SPDX-License-Identifier: Elastic-2.0

/** After a navigation to another page, focus moves to the main heading. */
export function useFocusMainHeading() {
  const route = useRoute()
  watch(
    () => route.path,
    async () => {
      await nextTick()
      document.querySelector<HTMLElement>('main h1')?.focus({ preventScroll: true })
    },
  )
}

// SPDX-License-Identifier: Elastic-2.0

/** After a navigation to another page, focus moves to the main heading. */
export function useFocusMainHeading() {
  function focusHeading() {
    const heading = document.querySelector<HTMLElement>('main h1')
    if (!heading) return
    heading.tabIndex = -1
    heading.focus({ preventScroll: true })
  }
  onMounted(focusHeading)
  const route = useRoute()
  watch(
    () => route.path,
    async () => {
      await nextTick()
      if (route.hash) return
      focusHeading()
    },
  )
}

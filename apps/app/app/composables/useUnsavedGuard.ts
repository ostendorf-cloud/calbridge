// SPDX-License-Identifier: Elastic-2.0

import type { Ref } from 'vue'

/**
 * Asks before a person leaves a page with unsaved changes. Navigation inside the app opens a dialog
 * of the app: `open` is its state, `leave` goes on, `stay` stays. The guard covers a change of the page and
 * a change of the route under the same page, for example another workflow. A refused Back leaves the
 * history where it was: the router puts it back when a navigation is refused. Closing the tab or
 * reloading shows the dialog of the browser, which is the only one that can stop that.
 */
export function useUnsavedGuard(dirty: Ref<boolean>) {
  const router = useRouter()
  const open = ref(false)
  let pending: string | null = null
  let allowed = false

  function guard(to: { fullPath: string }) {
    if (allowed || !dirty.value) return true
    pending = to.fullPath
    open.value = true
    return false
  }
  onBeforeRouteLeave(guard)
  onBeforeRouteUpdate(guard)

  async function leave() {
    allowed = true
    open.value = false
    const target = pending
    pending = null
    if (target) await router.push(target)
    allowed = false
  }

  function stay() {
    open.value = false
    pending = null
  }

  function warn(event: BeforeUnloadEvent) {
    if (dirty.value) event.preventDefault()
  }
  onMounted(() => window.addEventListener('beforeunload', warn))
  onBeforeUnmount(() => window.removeEventListener('beforeunload', warn))

  return { open, leave, stay }
}

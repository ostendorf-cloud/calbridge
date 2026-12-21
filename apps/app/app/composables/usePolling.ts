// SPDX-License-Identifier: Elastic-2.0

/** How often the status is read again while the tab is visible. */
export const pollIntervalMs = 30_000

/**
 * Reads again every 30 seconds while the tab is visible, and at once when the tab becomes visible
 * or the window gets focus. The API cannot push yet, so the status of connections, calendars and
 * accounts comes this way. A hidden tab asks for nothing.
 */
export function usePolling(refresh: () => unknown, interval = pollIntervalMs) {
  let timer: ReturnType<typeof setInterval> | undefined

  function tick() {
    if (document.visibilityState === 'visible') void refresh()
  }
  function onVisible() {
    if (document.visibilityState === 'visible') void refresh()
  }

  onMounted(() => {
    timer = setInterval(tick, interval)
    document.addEventListener('visibilitychange', onVisible)
    window.addEventListener('focus', onVisible)
  })
  onBeforeUnmount(() => {
    clearInterval(timer)
    document.removeEventListener('visibilitychange', onVisible)
    window.removeEventListener('focus', onVisible)
  })
}

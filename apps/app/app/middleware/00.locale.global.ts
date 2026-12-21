// SPDX-License-Identifier: Elastic-2.0

// A page without a locale (`/`, `/sign-in`, `/invite`, `/shares/accept`) goes to the same page under the
// chosen locale. The query and the fragment, which holds a token, go along. Every other path stays as it is:
// an old path answers not found.
export default defineNuxtRouteMiddleware((to) => {
  if (import.meta.server) return
  let stored: string | null
  try {
    stored = localStorage.getItem('calbridge_locale')
  } catch {
    stored = null
  }
  const locale = chooseLocale(stored, navigator.languages ?? [navigator.language])
  const search = to.fullPath.slice(to.path.length).split('#')[0] ?? ''
  const target = prefixedAddress(to.path, to.hash, locale, search)
  if (target) return navigateTo(target, { replace: true })
})

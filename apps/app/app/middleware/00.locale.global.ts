// SPDX-License-Identifier: Elastic-2.0

import { preferredLocale } from '#ui/locale'

// A page without a locale (`/`, `/sign-in`, `/invite`, `/shares/accept`) goes to the same page under the
// chosen locale. The query and the fragment, which holds a token, go along. Every other path stays as it is:
// an old path answers not found.
export default defineNuxtRouteMiddleware((to) => {
  if (import.meta.server) return
  const locale = preferredLocale(appLocales, defaultLocale)
  const search = to.fullPath.slice(to.path.length).split('#')[0] ?? ''
  const target = prefixedAddress(to.path, to.hash, locale, search)
  if (target) return navigateTo(target, { replace: true })
})

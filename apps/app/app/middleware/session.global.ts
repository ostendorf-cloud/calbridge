// SPDX-License-Identifier: Elastic-2.0

// Without a session every page except the public ones goes to the sign-in page of the active
// locale. When the API cannot be reached, the error page replaces the page.
export default defineNuxtRouteMiddleware(async (to) => {
  const nuxtApp = useNuxtApp()
  // The settings failed to load. The error page of the app is already showing.
  if (!nuxtApp.$api || to.path === '/sign-in/return' || to.path === '/account-mail') return
  // A path without a locale is the business of the locale middleware.
  if (prefixedAddress(to.path, to.hash, 'x')) return
  const { $i18n } = nuxtApp
  const session = useSessionStore()
  // The locale of the path counts. The active locale follows the path only after the navigation.
  const locale = localeOfPath(to.path) ?? $i18n.locale.value
  const result = await guardSession({ path: to.path }, { locale, loadSession: () => session.load() })
  if (result === null) return
  if ('redirect' in result) return navigateTo(result.redirect)
  throw createError({ fatal: true, statusCode: 503, statusMessage: 'unreachable' })
})

// SPDX-License-Identifier: Elastic-2.0

import { docsLink, licenseUrl, type Settings } from '../../shared/settings'

// The settings of the build: shared/settings.ts. They are written into every page. The file server
// writes the real addresses into the page when it starts, so the page a browser or a crawler gets
// is complete and the page the browser renders agrees with it.
export function useSiteSettings(): Settings {
  return useRuntimeConfig().public as unknown as Settings
}

// A link is null when its address is not set. The component then renders nothing: the file server
// leaves no element in the HTML for it either.
export function useSiteLinks() {
  const settings = useSiteSettings()
  const { locale } = useI18n()
  return computed(() => {
    const repository = settings.repositoryUrl || null
    return {
      docs: docsLink(settings, locale.value),
      stored: docsLink(settings, locale.value, '/concepts/stored-data'),
      repository,
      license: repository ? licenseUrl(settings) : null,
      // The legal pages are set by the operator: no address, no link.
      imprint: settings.imprintUrl || null,
      privacy: settings.privacyUrl || null,
    }
  })
}

// A link is rendered from a list with no entry or one, not from an element with v-if: the file
// server removes the element of an empty address, and Vue would expect a comment in its place.
export function oneOrNone(address: string | null): string[] {
  return address ? [address] : []
}

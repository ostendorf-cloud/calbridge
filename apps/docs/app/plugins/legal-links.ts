// SPDX-License-Identifier: Elastic-2.0

import { parseLegalLinks } from '../utils/legal-settings'

// Sets the links of the footer from the public settings of the site.
//
// The layer reads `duxt.legal` from the app config. In a production build it takes one snapshot of
// that config at the first read and never looks again, so a change after the page rendered does not
// reach the footer. The plugin therefore runs before the first render, on the server and in the
// browser. The prerender writes a placeholder, static-server writes the address into the HTML
// and into the public settings of the page, so both renders find the same value. No value means no
// link.
export default defineNuxtPlugin({
  name: 'legal-links',
  setup() {
    const links = parseLegalLinks(useRuntimeConfig().public.legal)
    if (links.imprint !== undefined || links.privacyPolicy !== undefined) {
      updateAppConfig({ duxt: { legal: links } })
    }
  },
})

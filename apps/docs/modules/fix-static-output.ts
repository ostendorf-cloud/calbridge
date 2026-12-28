// SPDX-License-Identifier: Elastic-2.0

import { defineNuxtModule } from '@nuxt/kit'
import { addDefaultLocaleRedirects } from '../build/default-locale'
import { fixSitemaps, removePreviews } from '../build/sitemap-alternates'
import { siteLocales } from '../site'

// The sitemap module lists a sitemap for every language of the theme and knows only some of the
// alternate links. After the prerender the sitemaps get the languages of the site and the
// alternate links of every page (build/sitemap-alternates.ts), and the previews of the layer, a
// development aid, are left out of the files.
export default defineNuxtModule({
  meta: { name: 'fix-static-output' },
  setup(_options, nuxt) {
    nuxt.hook('nitro:init', (nitro) => {
      nitro.hooks.hook('prerender:done', async () => {
        await fixSitemaps(nitro.options.output.publicDir, [...siteLocales], siteLocales[0])
      })
      // The static files of the layer are copied when the build ends, after the prerender.
      nitro.hooks.hook('compiled', async () => {
        await removePreviews(nitro.options.output.publicDir)
        await addDefaultLocaleRedirects(nitro.options.output.publicDir, nuxt.options.app.baseURL)
      })
    })
  },
})

// SPDX-License-Identifier: Elastic-2.0

import { localeSitemapXml } from '../../shared/seo'
import type { Settings } from '../../shared/settings'

// Written once at build time: the prerender renders this route into sitemap-en-US.xml.
export default defineEventHandler((event) => {
  setHeader(event, 'Content-Type', 'application/xml; charset=utf-8')
  return localeSitemapXml(useRuntimeConfig(event).public as unknown as Settings, 'en-US')
})
